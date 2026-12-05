package cache

import (
	"context"
	"time"

	"github.com/goforj/cache/cachecore"
)

// CoreAPI exposes basic cache metadata.
type CoreAPI interface {
	Driver() cachecore.Driver
	Ready(ctx context.Context) error
}

// ReadAPI exposes read-oriented cache operations.
type ReadAPI interface {
	GetBytes(ctx context.Context, key string) ([]byte, bool, error)
	BatchGetBytes(ctx context.Context, keys ...string) (map[string][]byte, error)
	GetString(ctx context.Context, key string) (string, bool, error)
	PullBytes(ctx context.Context, key string) ([]byte, bool, error)
}

// WriteAPI exposes write and invalidation operations.
type WriteAPI interface {
	SetBytes(ctx context.Context, key string, value []byte, ttl time.Duration) error
	SetString(ctx context.Context, key string, value string, ttl time.Duration) error
	BatchSetBytes(ctx context.Context, values map[string][]byte, ttl time.Duration) error
	Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	Delete(ctx context.Context, key string) error
	DeleteMany(ctx context.Context, keys ...string) error
	Flush(ctx context.Context) error
}

// CounterAPI exposes increment/decrement operations.
type CounterAPI interface {
	Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error)
	Decrement(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error)
}

// RateLimitAPI exposes rate limiting helpers.
type RateLimitAPI interface {
	RateLimit(ctx context.Context, key string, limit int64, window time.Duration) (RateLimitStatus, error)
}

// LockAPI exposes lock helpers based on cache keys.
type LockAPI interface {
	TryLock(ctx context.Context, key string, ttl time.Duration) (bool, error)
	Lock(ctx context.Context, key string, ttl, timeout time.Duration) (bool, error)
	Unlock(ctx context.Context, key string) error
}

// RememberAPI exposes remember and stale-remember helpers.
type RememberAPI interface {
	RememberBytes(ctx context.Context, key string, ttl time.Duration, fn func() ([]byte, error)) ([]byte, error)
	RememberStaleBytes(ctx context.Context, key string, ttl, staleTTL time.Duration, fn func() ([]byte, error)) ([]byte, bool, error)
}

// RefreshAheadAPI exposes refresh-ahead helpers.
type RefreshAheadAPI interface {
	RefreshAheadBytes(ctx context.Context, key string, ttl, refreshAhead time.Duration, fn func() ([]byte, error)) ([]byte, error)
}

// CacheAPI is the composed application-facing interface for Cache.
type CacheAPI interface {
	CoreAPI
	ReadAPI
	WriteAPI
	CounterAPI
	RateLimitAPI
	LockAPI
	RememberAPI
	RefreshAheadAPI
}

var _ CacheAPI = (*Cache)(nil)
