package cache

import (
	"context"
	"fmt"
	"strings"

	"deepwrite/api/internal/config"
)

// NewFromConfig builds the cache selected by cfg.Driver ("memory" or "redis").
// It is a convenience for bootstrap; callers that need custom behaviour can
// call NewMemory / NewRedis directly.
func NewFromConfig(ctx context.Context, cfg config.CacheConfig) (Cache, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Driver)) {
	case "", "memory":
		return NewMemory(), nil
	case "redis":
		return NewRedis(ctx, cfg.RedisURL)
	default:
		return nil, fmt.Errorf("cache: unsupported driver %q", cfg.Driver)
	}
}
