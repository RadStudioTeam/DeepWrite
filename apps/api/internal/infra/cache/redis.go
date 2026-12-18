package cache

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// KeyPrefix namespaces every key this application writes to Redis so that
// several deployments can share a Redis instance. Callers never include the
// prefix themselves; the Redis implementation adds it transparently.
const KeyPrefix = "dw:"

// redisDeleteBatch bounds the number of keys removed per DEL round trip.
const redisDeleteBatch = 500

// incrScript increments a key and sets its TTL only when it was created by
// this call. This mirrors the memory cache and gives a fixed window (an
// existing key keeps its original deadline, so repeated increments cannot
// extend a rate-limit window).
var incrScript = redis.NewScript(`
local v = redis.call('INCR', KEYS[1])
if v == 1 and tonumber(ARGV[1]) > 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return v
`)

// Redis is a Cache backed by a Redis server (go-redis v9). All keys are
// transparently prefixed with KeyPrefix ("dw:").
type Redis struct {
	client *redis.Client
}

// NewRedis connects to rawURL (e.g. "redis://localhost:6379/0") and verifies
// the connection with PING before returning. A bare host:port is accepted and
// treated as redis://host:port.
func NewRedis(ctx context.Context, rawURL string) (Cache, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("cache: redis URL is empty")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "redis://" + rawURL
	}
	opts, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("cache: invalid redis URL: %w", err)
	}
	// Fail fast instead of blocking startup indefinitely on an unreachable
	// server. If the caller supplied a deadline, honour it.
	pingCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		pingCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	client := redis.NewClient(opts)
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("cache: redis ping failed: %w", err)
	}
	return &Redis{client: client}, nil
}

func (r *Redis) fullKey(key string) string { return KeyPrefix + key }

// Get returns the stored value or a miss.
func (r *Redis) Get(ctx context.Context, key string) ([]byte, bool, error) {
	b, err := r.client.Get(ctx, r.fullKey(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("cache: get %q: %w", key, err)
	}
	return b, true, nil
}

// Set stores value. A non-positive ttl means no expiry.
func (r *Redis) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl < 0 {
		ttl = 0
	}
	if err := r.client.Set(ctx, r.fullKey(key), value, ttl).Err(); err != nil {
		return fmt.Errorf("cache: set %q: %w", key, err)
	}
	return nil
}

// Delete removes key.
func (r *Redis) Delete(ctx context.Context, key string) error {
	if err := r.client.Del(ctx, r.fullKey(key)).Err(); err != nil {
		return fmt.Errorf("cache: delete %q: %w", key, err)
	}
	return nil
}

// DeletePrefix removes every key starting with prefix using SCAN (never
// KEYS). The pattern is escaped so that glob characters in the prefix are
// matched literally.
func (r *Redis) DeletePrefix(ctx context.Context, prefix string) error {
	pattern := r.fullKey(escapeGlob(prefix)) + "*"
	var batch []string
	iter := r.client.Scan(ctx, 0, pattern, 200).Iterator()
	for iter.Next(ctx) {
		batch = append(batch, iter.Val())
		if len(batch) >= redisDeleteBatch {
			if err := r.client.Del(ctx, batch...).Err(); err != nil {
				return fmt.Errorf("cache: delete prefix %q: %w", prefix, err)
			}
			batch = batch[:0]
		}
	}
	if err := iter.Err(); err != nil {
		return fmt.Errorf("cache: scan prefix %q: %w", prefix, err)
	}
	if len(batch) > 0 {
		if err := r.client.Del(ctx, batch...).Err(); err != nil {
			return fmt.Errorf("cache: delete prefix %q: %w", prefix, err)
		}
	}
	return nil
}

// Incr atomically increments key and returns the new value. The TTL is set
// only when this call creates the key.
func (r *Redis) Incr(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	ms := ttl.Milliseconds()
	if ttl > 0 && ms == 0 {
		ms = 1 // PEXPIRE 0 would delete the key
	}
	if ttl <= 0 {
		ms = 0
	}
	n, err := incrScript.Run(ctx, r.client, []string{r.fullKey(key)}, ms).Int64()
	if err != nil {
		return 0, fmt.Errorf("cache: incr %q: %w", key, err)
	}
	return n, nil
}

// SetNX sets key only when it does not already exist.
func (r *Redis) SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	if ttl < 0 {
		ttl = 0
	}
	ok, err := r.client.SetNX(ctx, r.fullKey(key), value, ttl).Result()
	if err != nil {
		return false, fmt.Errorf("cache: setnx %q: %w", key, err)
	}
	return ok, nil
}

// TTL reports the remaining lifetime: -2 when missing, -1 when the key has no
// expiry (the same nanosecond-duration convention as go-redis).
func (r *Redis) TTL(ctx context.Context, key string) (time.Duration, error) {
	ttl, err := r.client.TTL(ctx, r.fullKey(key)).Result()
	if err != nil {
		return 0, fmt.Errorf("cache: ttl %q: %w", key, err)
	}
	return ttl, nil
}

// Ping checks the Redis connection.
func (r *Redis) Ping(ctx context.Context) error {
	if err := r.client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("cache: ping: %w", err)
	}
	return nil
}

// Close closes the underlying connection pool.
func (r *Redis) Close() error {
	if err := r.client.Close(); err != nil {
		return fmt.Errorf("cache: close: %w", err)
	}
	return nil
}

// escapeGlob makes a literal string safe for use inside a Redis glob pattern.
func escapeGlob(s string) string {
	if !strings.ContainsAny(s, `*?[]\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for _, ch := range s {
		switch ch {
		case '*', '?', '[', ']', '\\':
			b.WriteByte('\\')
		}
		b.WriteRune(ch)
	}
	return b.String()
}

var _ Cache = (*Redis)(nil)
