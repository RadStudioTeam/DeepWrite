// Package cache defines the small key-value port used for OTP state, rate
// limits, RAG caches and query-embedding caches. Implementations: memory
// (single process) and redis (shared across instances).
package cache

import (
	"context"
	"time"
)

type Cache interface {
	// Get returns (value, true, nil) on a hit. A miss is (nil, false, nil).
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
	// DeletePrefix removes all keys starting with prefix. It is used to
	// invalidate RAG caches when a knowledge base changes.
	DeletePrefix(ctx context.Context, prefix string) error
	// Incr atomically increments key, setting the TTL when the key is created,
	// and returns the new value.
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// SetNX sets key only if it does not exist. Returns true when set.
	SetNX(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	// TTL returns the remaining lifetime, -1 if no expiry and -2 if missing.
	TTL(ctx context.Context, key string) (time.Duration, error)
	Ping(ctx context.Context) error
	Close() error
}
