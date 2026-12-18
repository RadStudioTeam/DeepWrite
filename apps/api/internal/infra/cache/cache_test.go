package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"deepwrite/api/internal/config"
)

func TestMemoryBasics(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryWithInterval(0) // no background janitor: exercise lazy expiry
	defer m.Close()

	if v, ok, err := m.Get(ctx, "missing"); err != nil || ok || v != nil {
		t.Fatalf("Get(missing) = %v, %v, %v", v, ok, err)
	}
	if ttl, err := m.TTL(ctx, "missing"); err != nil || ttl != -2 {
		t.Fatalf("TTL(missing) = %v, %v; want -2", ttl, err)
	}

	if err := m.Set(ctx, "k", []byte("value"), 5*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	v, ok, err := m.Get(ctx, "k")
	if err != nil || !ok || string(v) != "value" {
		t.Fatalf("Get = %q, %v, %v", v, ok, err)
	}
	// Get returns a copy: mutating it must not change the stored value.
	v[0] = 'X'
	if got, _, _ := m.Get(ctx, "k"); string(got) != "value" {
		t.Fatalf("stored value was mutated through the returned slice: %q", got)
	}
	// Set copies the input too.
	buf := []byte("original")
	if err := m.Set(ctx, "copy", buf, 0); err != nil {
		t.Fatalf("Set no-expiry: %v", err)
	}
	buf[0] = 'Z'
	if got, _, _ := m.Get(ctx, "copy"); string(got) != "original" {
		t.Fatalf("stored value aliases the caller's slice: %q", got)
	}
	if ttl, _ := m.TTL(ctx, "k"); ttl <= 4*time.Second || ttl > 5*time.Second {
		t.Fatalf("TTL(k) = %v, want ~5s", ttl)
	}
	if ttl, _ := m.TTL(ctx, "copy"); ttl != -1 {
		t.Fatalf("TTL(no expiry) = %v, want -1", ttl)
	}

	// Expiry is lazy: after the deadline Get misses and TTL says -2.
	if err := m.Set(ctx, "short", []byte("x"), 20*time.Millisecond); err != nil {
		t.Fatalf("Set short: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if v, ok, _ := m.Get(ctx, "short"); ok || v != nil {
		t.Fatalf("expired key still returned: %q, %v", v, ok)
	}
	if ttl, _ := m.TTL(ctx, "short"); ttl != -2 {
		t.Fatalf("TTL(expired) = %v, want -2", ttl)
	}

	// Delete and DeletePrefix.
	_ = m.Set(ctx, "rag:s1:a", []byte("a"), time.Minute)
	_ = m.Set(ctx, "rag:s1:b", []byte("b"), time.Minute)
	_ = m.Set(ctx, "rag:s2:a", []byte("c"), time.Minute)
	_ = m.Set(ctx, "other", []byte("d"), time.Minute)
	if err := m.DeletePrefix(ctx, "rag:s1:"); err != nil {
		t.Fatalf("DeletePrefix: %v", err)
	}
	for _, key := range []string{"rag:s1:a", "rag:s1:b"} {
		if _, ok, _ := m.Get(ctx, key); ok {
			t.Fatalf("%s survived DeletePrefix", key)
		}
	}
	for _, key := range []string{"rag:s2:a", "other", "k"} {
		if _, ok, _ := m.Get(ctx, key); !ok {
			t.Fatalf("%s was removed by an unrelated DeletePrefix", key)
		}
	}
	if err := m.Delete(ctx, "other"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok, _ := m.Get(ctx, "other"); ok {
		t.Fatalf("Delete did not remove the key")
	}
	_ = m.Delete(ctx, "never-existed") // not an error
	// Empty prefix removes everything.
	if err := m.DeletePrefix(ctx, ""); err != nil {
		t.Fatalf("DeletePrefix(empty): %v", err)
	}
	if _, ok, _ := m.Get(ctx, "rag:s2:a"); ok {
		t.Fatalf("DeletePrefix(empty) left a key behind")
	}
}

func TestMemorySetNX(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryWithInterval(0)
	defer m.Close()

	ok, err := m.SetNX(ctx, "lock", []byte("a"), 100*time.Millisecond)
	if err != nil || !ok {
		t.Fatalf("first SetNX = %v, %v; want true", ok, err)
	}
	ok, err = m.SetNX(ctx, "lock", []byte("b"), time.Minute)
	if err != nil || ok {
		t.Fatalf("second SetNX = %v, %v; want false", ok, err)
	}
	if v, _, _ := m.Get(ctx, "lock"); string(v) != "a" {
		t.Fatalf("SetNX overwrote an existing key: %q", v)
	}
	// The failed SetNX must not have extended the TTL.
	if ttl, _ := m.TTL(ctx, "lock"); ttl > 100*time.Millisecond {
		t.Fatalf("failed SetNX changed TTL to %v", ttl)
	}
	time.Sleep(130 * time.Millisecond)
	ok, err = m.SetNX(ctx, "lock", []byte("c"), time.Minute)
	if err != nil || !ok {
		t.Fatalf("SetNX after expiry = %v, %v; want true", ok, err)
	}
	if v, _, _ := m.Get(ctx, "lock"); string(v) != "c" {
		t.Fatalf("SetNX after expiry value = %q", v)
	}
	// No-expiry SetNX.
	if ok, _ := m.SetNX(ctx, "forever", []byte("x"), 0); !ok {
		t.Fatalf("SetNX no-expiry failed")
	}
	if ttl, _ := m.TTL(ctx, "forever"); ttl != -1 {
		t.Fatalf("TTL(SetNX no-expiry) = %v, want -1", ttl)
	}
}

func TestMemoryIncr(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryWithInterval(0)
	defer m.Close()

	n, err := m.Incr(ctx, "counter", 150*time.Millisecond)
	if err != nil || n != 1 {
		t.Fatalf("Incr new = %d, %v; want 1", n, err)
	}
	if ttl, _ := m.TTL(ctx, "counter"); ttl <= 0 || ttl > 150*time.Millisecond {
		t.Fatalf("TTL after first Incr = %v, want ~150ms", ttl)
	}
	n, _ = m.Incr(ctx, "counter", time.Minute)
	if n != 2 {
		t.Fatalf("Incr existing = %d, want 2", n)
	}
	// The TTL is set only when the key is created (fixed window, not sliding).
	if ttl, _ := m.TTL(ctx, "counter"); ttl > 150*time.Millisecond {
		t.Fatalf("Incr extended the existing TTL to %v", ttl)
	}
	// After expiry the counter restarts at 1 with a fresh TTL.
	time.Sleep(180 * time.Millisecond)
	n, err = m.Incr(ctx, "counter", 5*time.Second)
	if err != nil || n != 1 {
		t.Fatalf("Incr after expiry = %d, %v; want 1", n, err)
	}
	if ttl, _ := m.TTL(ctx, "counter"); ttl <= 4*time.Second {
		t.Fatalf("TTL after re-create = %v", ttl)
	}
	// No-expiry counters.
	if n, _ := m.Incr(ctx, "plain", 0); n != 1 {
		t.Fatalf("Incr no-expiry = %d", n)
	}
	if ttl, _ := m.TTL(ctx, "plain"); ttl != -1 {
		t.Fatalf("TTL(plain) = %v, want -1", ttl)
	}
	// Non-integer values error like Redis INCR.
	_ = m.Set(ctx, "text", []byte("abc"), time.Minute)
	if _, err := m.Incr(ctx, "text", time.Minute); err == nil {
		t.Fatalf("Incr on a non-integer value should fail")
	}
	// Large counters are exact.
	for i := 0; i < 5; i++ {
		if _, err := m.Incr(ctx, "big", time.Minute); err != nil {
			t.Fatalf("Incr big: %v", err)
		}
	}
	if v, _, _ := m.Get(ctx, "big"); string(v) != "5" {
		t.Fatalf("big counter value = %q, want 5", v)
	}
}

func TestMemoryBackgroundJanitorAndClose(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryWithInterval(10 * time.Millisecond)
	_ = m.Set(ctx, "ephemeral", []byte("x"), 25*time.Millisecond)
	_ = m.Set(ctx, "kept", []byte("y"), time.Minute)

	// Without any read, the janitor should drop the expired entry.
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		m.mu.RLock()
		_, ephemeralPresent := m.items["ephemeral"]
		m.mu.RUnlock()
		if !ephemeralPresent {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("janitor did not remove the expired entry")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok, _ := m.Get(ctx, "kept"); !ok {
		t.Fatalf("janitor removed a live entry")
	}

	if err := m.Ping(ctx); err != nil {
		t.Fatalf("Ping before Close: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := m.Ping(ctx); !errors.Is(err, errClosed) {
		t.Fatalf("Ping after Close = %v, want errClosed", err)
	}
	if _, ok, _ := m.Get(ctx, "kept"); ok {
		t.Fatalf("Close should drop entries")
	}
}

func TestMemoryConcurrentAccess(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryWithInterval(5 * time.Millisecond)
	defer m.Close()

	const workers = 12
	const perWorker = 100
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				if _, err := m.Incr(ctx, "shared-counter", time.Minute); err != nil {
					t.Errorf("Incr: %v", err)
					return
				}
				_ = m.Set(ctx, fmt.Sprintf("key:%d:%d", w, i), []byte("v"), 20*time.Millisecond)
				_, _, _ = m.Get(ctx, "shared-counter")
				_, _ = m.TTL(ctx, "shared-counter")
				_, _ = m.SetNX(ctx, "once", []byte("1"), time.Minute)
				_ = m.Delete(ctx, fmt.Sprintf("key:%d:%d", w, i-1))
				_ = m.DeletePrefix(ctx, "nonexistent:")
			}
		}(w)
	}
	wg.Wait()

	v, ok, err := m.Get(ctx, "shared-counter")
	if err != nil || !ok || string(v) != fmt.Sprintf("%d", workers*perWorker) {
		t.Fatalf("shared counter = %q, ok=%v err=%v; want %d", v, ok, err, workers*perWorker)
	}
	// Exactly one SetNX winner is implied by the key existing with value "1".
	if v, _, _ := m.Get(ctx, "once"); string(v) != "1" {
		t.Fatalf("SetNX key = %q", v)
	}
}

func TestNewFromConfigMemoryAndErrors(t *testing.T) {
	ctx := context.Background()
	c, err := NewFromConfig(ctx, config.CacheConfig{Driver: "memory"})
	if err != nil {
		t.Fatalf("NewFromConfig(memory): %v", err)
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("memory ping: %v", err)
	}
	_ = c.Close()
	// Empty driver defaults to memory.
	if c, err := NewFromConfig(ctx, config.CacheConfig{}); err != nil {
		t.Fatalf("NewFromConfig(empty): %v", err)
	} else {
		_ = c.Close()
	}
	if _, err := NewFromConfig(ctx, config.CacheConfig{Driver: "memcached"}); err == nil {
		t.Fatalf("unsupported driver should error")
	}
	if _, err := NewFromConfig(ctx, config.CacheConfig{Driver: "redis", RedisURL: "http://not-redis:6379"}); err == nil {
		t.Fatalf("invalid redis URL should error")
	}
}

func TestNewRedisValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := NewRedis(ctx, ""); err == nil {
		t.Fatalf("empty URL should error")
	}
	if _, err := NewRedis(ctx, "http://127.0.0.1:6379"); err == nil {
		t.Fatalf("http URL should error")
	}
	// A refused connection fails fast (bounded context) instead of returning a
	// client that can never reach Redis.
	cctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	if _, err := NewRedis(cctx, "redis://127.0.0.1:1/0"); err == nil {
		t.Fatalf("unreachable Redis should error")
	}
	// A bare host:port is accepted (treated as redis://host:port) and reaches
	// the same connection error rather than a parse error.
	cctx2, cancel2 := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel2()
	if _, err := NewRedis(cctx2, "127.0.0.1:1"); err == nil {
		t.Fatalf("unreachable bare host:port should error")
	}
}

// TestRedisIntegration runs the same contract against a real Redis when
// TEST_REDIS_URL is set (for example redis://127.0.0.1:6379/1). It is skipped
// in normal test runs so tests never depend on Redis being available.
func TestRedisIntegration(t *testing.T) {
	rawURL := os.Getenv("TEST_REDIS_URL")
	if rawURL == "" {
		t.Skip("TEST_REDIS_URL not set; skipping Redis integration test")
	}
	ctx := context.Background()
	c, err := NewRedis(ctx, rawURL)
	if err != nil {
		t.Fatalf("NewRedis: %v", err)
	}
	defer c.Close()
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	prefix := "test:" + fmt.Sprintf("%d", time.Now().UnixNano()) + ":"
	key := prefix + "key"
	if v, ok, err := c.Get(ctx, key); err != nil || ok || v != nil {
		t.Fatalf("Get missing = %v, %v, %v", v, ok, err)
	}
	if err := c.Set(ctx, key, []byte("value"), 5*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if v, ok, err := c.Get(ctx, key); err != nil || !ok || string(v) != "value" {
		t.Fatalf("Get = %q, %v, %v", v, ok, err)
	}
	// Keys live under the dw: namespace.
	opts, _ := redis.ParseURL(rawURL)
	raw := redis.NewClient(opts)
	defer raw.Close()
	if n, err := raw.Exists(ctx, KeyPrefix+key).Result(); err != nil || n != 1 {
		t.Fatalf("expected %s%s in Redis, exists=%d err=%v", KeyPrefix, key, n, err)
	}
	if ttl, err := c.TTL(ctx, key); err != nil || ttl <= 0 || ttl > 5*time.Second {
		t.Fatalf("TTL = %v, %v", ttl, err)
	}
	if ttl, _ := c.TTL(ctx, prefix+"missing"); ttl != -2 {
		t.Fatalf("TTL(missing) = %v, want -2", ttl)
	}
	// No-expiry key.
	noExp := prefix + "noexp"
	if err := c.Set(ctx, noExp, []byte("x"), 0); err != nil {
		t.Fatalf("Set no-expiry: %v", err)
	}
	if ttl, _ := c.TTL(ctx, noExp); ttl != -1 {
		t.Fatalf("TTL(no expiry) = %v, want -1", ttl)
	}

	// SetNX.
	nx := prefix + "nx"
	if ok, err := c.SetNX(ctx, nx, []byte("a"), time.Minute); err != nil || !ok {
		t.Fatalf("first SetNX = %v, %v", ok, err)
	}
	if ok, err := c.SetNX(ctx, nx, []byte("b"), time.Minute); err != nil || ok {
		t.Fatalf("second SetNX = %v, %v", ok, err)
	}
	if v, _, _ := c.Get(ctx, nx); string(v) != "a" {
		t.Fatalf("SetNX overwrote value: %q", v)
	}

	// Incr: TTL applies only at creation.
	counter := prefix + "counter"
	if n, err := c.Incr(ctx, counter, 150*time.Millisecond); err != nil || n != 1 {
		t.Fatalf("Incr new = %d, %v", n, err)
	}
	if n, err := c.Incr(ctx, counter, time.Minute); err != nil || n != 2 {
		t.Fatalf("Incr existing = %d, %v", n, err)
	}
	if ttl, _ := c.TTL(ctx, counter); ttl > 150*time.Millisecond {
		t.Fatalf("Incr extended TTL to %v", ttl)
	}
	time.Sleep(200 * time.Millisecond)
	if n, err := c.Incr(ctx, counter, time.Minute); err != nil || n != 1 {
		t.Fatalf("Incr after expiry = %d, %v", n, err)
	}

	// Expiry.
	short := prefix + "short"
	if err := c.Set(ctx, short, []byte("x"), 100*time.Millisecond); err != nil {
		t.Fatalf("Set short: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if v, ok, _ := c.Get(ctx, short); ok || v != nil {
		t.Fatalf("expired key returned")
	}

	// DeletePrefix only removes matching keys.
	for _, k := range []string{"a", "b", "c"} {
		if err := c.Set(ctx, prefix+"del:"+k, []byte("v"), time.Minute); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	if err := c.Set(ctx, prefix+"keep", []byte("v"), time.Minute); err != nil {
		t.Fatalf("Set keep: %v", err)
	}
	if err := c.DeletePrefix(ctx, prefix+"del:"); err != nil {
		t.Fatalf("DeletePrefix: %v", err)
	}
	for _, k := range []string{"a", "b", "c"} {
		if _, ok, _ := c.Get(ctx, prefix+"del:"+k); ok {
			t.Fatalf("DeletePrefix left %s", k)
		}
	}
	if _, ok, _ := c.Get(ctx, prefix+"keep"); !ok {
		t.Fatalf("DeletePrefix removed an unrelated key")
	}

	// Delete.
	_ = c.Delete(ctx, prefix+"keep")
	if _, ok, _ := c.Get(ctx, prefix+"keep"); ok {
		t.Fatalf("Delete failed")
	}

	// Concurrent Incr is atomic across goroutines.
	race := prefix + "race"
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := c.Incr(ctx, race, time.Minute); err != nil {
					t.Errorf("Incr: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if v, _, _ := c.Get(ctx, race); string(v) != "200" {
		t.Fatalf("race counter = %q, want 200", v)
	}

	// Clean up the test namespace (also exercises DeletePrefix with an empty
	// relative prefix under dw:).
	if err := c.DeletePrefix(ctx, prefix); err != nil {
		t.Fatalf("cleanup DeletePrefix: %v", err)
	}
	keys, err := raw.Keys(ctx, KeyPrefix+prefix+"*").Result()
	if err != nil {
		t.Fatalf("verify cleanup: %v", err)
	}
	if len(keys) != 0 {
		t.Fatalf("leftover keys after cleanup: %v", keys)
	}
}

func TestEscapeGlob(t *testing.T) {
	cases := map[string]string{
		"plain":       "plain",
		"rag:space:1": "rag:space:1",
		"a*b":         `a\*b`,
		"a?b":         `a\?b`,
		"a[0]":        `a\[0\]`,
		`a\b`:         `a\\b`,
		"*?[]\\":      `\*\?\[\]\\`,
	}
	for in, want := range cases {
		if got := escapeGlob(in); got != want {
			t.Fatalf("escapeGlob(%q) = %q, want %q", in, got, want)
		}
	}
	if !strings.HasPrefix(escapeGlob("*"), `\`) {
		t.Fatalf("glob characters must be escaped")
	}
}
