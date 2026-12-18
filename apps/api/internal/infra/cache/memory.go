package cache

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// errClosed is returned by Ping after Close. Other operations keep working on
// the in-memory map; Close only stops background maintenance and drops data.
var errClosed = errors.New("cache: closed")

const (
	// defaultJanitorInterval is how often the background janitor sweeps
	// expired entries. Reads also expire entries lazily, so this only bounds
	// memory retained for keys that are never read again.
	defaultJanitorInterval = 30 * time.Second
)

type memoryEntry struct {
	value     []byte
	expiresAt time.Time // zero means no expiry
}

func (e memoryEntry) expired(now time.Time) bool {
	return !e.expiresAt.IsZero() && !now.Before(e.expiresAt)
}

// Memory is a process-local Cache. It is safe for concurrent use and is the
// default for single-instance/demo deployments. It intentionally mimics the
// Redis semantics used by the rest of the app: TTL returns -1 for keys without
// expiry and -2 for missing keys (in nanoseconds, like go-redis does).
type Memory struct {
	mu     sync.RWMutex
	items  map[string]memoryEntry
	stop   chan struct{}
	once   sync.Once
	closed bool
}

// NewMemory returns a ready-to-use in-memory cache with background expiry.
func NewMemory() Cache {
	return NewMemoryWithInterval(defaultJanitorInterval)
}

// NewMemoryWithInterval is NewMemory with a custom janitor interval. A
// non-positive interval disables background sweeping (reads still expire
// lazily). Exposed mainly for tests.
func NewMemoryWithInterval(interval time.Duration) *Memory {
	m := &Memory{
		items: make(map[string]memoryEntry),
		stop:  make(chan struct{}),
	}
	if interval > 0 {
		go m.janitor(interval)
	}
	return m
}

func (m *Memory) janitor(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case now := <-t.C:
			m.mu.Lock()
			for k, e := range m.items {
				if e.expired(now) {
					delete(m.items, k)
				}
			}
			m.mu.Unlock()
		}
	}
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// Get returns a copy of the stored value.
func (m *Memory) Get(_ context.Context, key string) ([]byte, bool, error) {
	now := time.Now()
	m.mu.RLock()
	e, ok := m.items[key]
	if !ok || e.expired(now) {
		m.mu.RUnlock()
		if ok {
			// Lazily drop the expired entry.
			m.mu.Lock()
			if cur, still := m.items[key]; still && cur.expired(now) {
				delete(m.items, key)
			}
			m.mu.Unlock()
		}
		return nil, false, nil
	}
	v := cloneBytes(e.value)
	m.mu.RUnlock()
	return v, true, nil
}

// Set stores a copy of value. A non-positive ttl means no expiry.
func (m *Memory) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	e := memoryEntry{value: cloneBytes(value)}
	if ttl > 0 {
		e.expiresAt = time.Now().Add(ttl)
	}
	m.mu.Lock()
	m.items[key] = e
	m.mu.Unlock()
	return nil
}

// Delete removes key. Missing keys are not an error.
func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	delete(m.items, key)
	m.mu.Unlock()
	return nil
}

// DeletePrefix removes every key that starts with prefix.
func (m *Memory) DeletePrefix(_ context.Context, prefix string) error {
	m.mu.Lock()
	for k := range m.items {
		if strings.HasPrefix(k, prefix) {
			delete(m.items, k)
		}
	}
	m.mu.Unlock()
	return nil
}

// Incr atomically increments the integer stored at key (missing or expired
// keys start at 0) and returns the new value. The TTL is applied only when the
// key is created, matching Redis INCR + a one-time EXPIRE.
func (m *Memory) Incr(_ context.Context, key string, ttl time.Duration) (int64, error) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.items[key]
	if !ok || e.expired(now) {
		e = memoryEntry{expiresAt: expiry(now, ttl)}
		e.value = []byte("1")
		m.items[key] = e
		return 1, nil
	}
	n, err := strconv.ParseInt(string(e.value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("cache: value at %q is not an integer", key)
	}
	n++
	e.value = []byte(strconv.FormatInt(n, 10))
	m.items[key] = e
	return n, nil
}

// SetNX sets key only when it is absent or expired. Returns true when set.
func (m *Memory) SetNX(_ context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.items[key]; ok && !e.expired(now) {
		return false, nil
	}
	e := memoryEntry{value: cloneBytes(value), expiresAt: expiry(now, ttl)}
	m.items[key] = e
	return true, nil
}

// TTL reports the remaining lifetime. It returns -2 (as a duration, the same
// convention as go-redis) when the key is absent, -1 when it has no expiry.
func (m *Memory) TTL(_ context.Context, key string) (time.Duration, error) {
	now := time.Now()
	m.mu.RLock()
	e, ok := m.items[key]
	m.mu.RUnlock()
	if !ok {
		return -2, nil
	}
	if e.expired(now) {
		m.mu.Lock()
		if cur, still := m.items[key]; still && cur.expired(now) {
			delete(m.items, key)
		}
		m.mu.Unlock()
		return -2, nil
	}
	if e.expiresAt.IsZero() {
		return -1, nil
	}
	return e.expiresAt.Sub(now), nil
}

// Ping reports cache health.
func (m *Memory) Ping(_ context.Context) error {
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return errClosed
	}
	return nil
}

// Close stops background maintenance and drops all entries. It is safe to
// call multiple times.
func (m *Memory) Close() error {
	m.once.Do(func() {
		m.mu.Lock()
		m.closed = true
		close(m.stop)
		m.items = make(map[string]memoryEntry)
		m.mu.Unlock()
	})
	return nil
}

func expiry(now time.Time, ttl time.Duration) time.Time {
	if ttl <= 0 {
		return time.Time{}
	}
	return now.Add(ttl)
}

var _ Cache = (*Memory)(nil)
