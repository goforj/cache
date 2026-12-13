package rediscache

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
	"goforj.dev/cache/cachecore"
)

const (
	defaultTTL        = 5 * time.Minute
	defaultPrefix     = "app"
	redisReadTimeout  = 3 * time.Second
	redisWriteTimeout = 3 * time.Second
	redisKeepAlive    = 5 * time.Minute
)

// Client provides one borrowed Redigo connection per operation. A *redis.Pool implements Client.
type Client interface {
	GetContext(context.Context) (redis.Conn, error)
}

const releaseLockScript = `
if redis.call("get", KEYS[1]) == ARGV[1] then
  return redis.call("del", KEYS[1])
end
return 0
`

// Config configures a Redis-backed cache store.
type Config struct {
	cachecore.BaseConfig
	Addr      string
	Username  string
	Password  string
	DB        int
	TLSConfig *tls.Config
	Client    Client
}

type store struct {
	client     Client
	defaultTTL time.Duration
	prefix     string
}

// New builds a Redis-backed cachecore.Store.
//
// Defaults:
// - DefaultTTL: 5*time.Minute when zero
// - Prefix: "app" when empty
// - Addr: empty by default (no client auto-created unless Addr is set)
// - Client: optional advanced override (takes precedence when set)
// - Client accepts a caller-owned Redigo pool. Lock release requires EVAL.
// - If neither Client nor Addr is set, operations return errors until a client is provided
//
// Example: explicit Redis driver config
//
//	store := rediscache.New(rediscache.Config{
//		BaseConfig: cachecore.BaseConfig{
//			DefaultTTL: 5 * time.Minute,
//			Prefix:     "app",
//		},
//		Addr: "127.0.0.1:6379",
//	})
//	fmt.Println(store.Driver()) // redis
func New(cfg Config) cachecore.Store {
	ttl := cfg.DefaultTTL
	if ttl <= 0 {
		ttl = defaultTTL
	}
	prefix := cfg.Prefix
	if prefix == "" {
		prefix = defaultPrefix
	}
	client := cfg.Client
	if client == nil && cfg.Addr != "" {
		client = newPool(cfg)
	}
	backend := &store{
		client:     client,
		defaultTTL: ttl,
		prefix:     prefix,
	}
	wrapped, _ := cachecore.WrapStore(backend, cfg.BaseConfig)
	return wrapped
}

// newPool retains authentication and database selection for every new socket.
func newPool(cfg Config) *redis.Pool {
	return &redis.Pool{
		MaxIdle: 16, MaxActive: 64, Wait: true, IdleTimeout: time.Minute,
		DialContext: func(ctx context.Context) (redis.Conn, error) {
			return redis.DialContext(ctx, "tcp", cfg.Addr,
				redis.DialUsername(cfg.Username),
				redis.DialPassword(cfg.Password),
				redis.DialDatabase(cfg.DB),
				redis.DialUseTLS(cfg.TLSConfig != nil),
				redis.DialTLSConfig(cfg.TLSConfig),
				redis.DialConnectTimeout(5*time.Second),
				redis.DialReadTimeout(redisReadTimeout),
				redis.DialWriteTimeout(redisWriteTimeout),
				redis.DialKeepAlive(redisKeepAlive),
			)
		},
	}
}

// command avoids replaying mutations after a lost response.
func (s *store) command(ctx context.Context, cmd string, args ...any) (any, error) {
	if s.client == nil {
		return nil, errors.New("redis cache client unavailable")
	}
	c, err := s.client.GetContext(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return redis.DoContext(c, ctx, cmd, args...)
}

// milliseconds preserves positive sub-millisecond expirations as the smallest Redis TTL.
func (s *store) milliseconds(ttl time.Duration) int64 {
	if ttl <= 0 {
		ttl = s.defaultTTL
	}
	// Redis accepts whole milliseconds. Round up without overflowing a long lease.
	return 1 + (ttl - 1).Milliseconds()
}

// scan treats namespace punctuation literally so Flush cannot delete a neighboring prefix.
func (s *store) scan(ctx context.Context, cursor uint64) ([]string, uint64, error) {
	pattern := strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[").Replace(s.prefix) + ":*"
	values, err := redis.Values(s.command(ctx, "SCAN", cursor, "MATCH", pattern, "COUNT", 200))
	if err != nil {
		return nil, 0, err
	}
	var keys []string
	_, err = redis.Scan(values, &cursor, &keys)
	return keys, cursor, err
}

// Driver identifies the backend for diagnostics and capability-specific behavior.
func (s *store) Driver() cachecore.Driver {
	return cachecore.DriverRedis
}

// Ready verifies that the backend can serve cache operations.
func (s *store) Ready(ctx context.Context) error {
	_, err := s.command(ctx, "PING")
	return err
}

// Get returns an owned copy of a stored value and distinguishes misses from failures.
func (s *store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	value, err := redis.Bytes(s.command(ctx, "GET", s.cacheKey(key)))
	if err != nil {
		if errors.Is(err, redis.ErrNil) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return value, true, nil
}

// Set stores an owned copy of a value using the requested or default TTL.
func (s *store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	_, err := s.command(ctx, "SET", s.cacheKey(key), value, "PX", s.milliseconds(ttl))
	return err
}

// Add stores a value only when the key is currently absent.
func (s *store) Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	reply, err := s.command(ctx, "SET", s.cacheKey(key), value, "PX", s.milliseconds(ttl), "NX")
	return reply != nil && err == nil, err
}

// LockAcquire atomically records owner when key is absent.
func (s *store) LockAcquire(ctx context.Context, key string, owner []byte, ttl time.Duration) (bool, error) {
	return s.Add(ctx, key, owner, ttl)
}

// LockRelease deletes key only when Redis still stores owner.
func (s *store) LockRelease(ctx context.Context, key string, owner []byte) (bool, error) {
	released, err := redis.Int64(s.command(ctx, "EVAL", releaseLockScript, 1, s.cacheKey(key), owner))
	if err != nil {
		return false, err
	}
	return released == 1, nil
}

// Increment atomically adds delta while preserving the store's TTL contract.
func (s *store) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	cacheKey := s.cacheKey(key)
	value, err := redis.Int64(s.command(ctx, "INCRBY", cacheKey, delta))
	if err != nil {
		return 0, err
	}
	if ttl <= 0 {
		ttl = s.defaultTTL
	}
	if ttl > 0 {
		if _, expireErr := s.command(ctx, "PEXPIRE", cacheKey, s.milliseconds(ttl)); expireErr != nil {
			return 0, fmt.Errorf("expire cache key: %w", expireErr)
		}
	}
	return value, nil
}

// Decrement atomically subtracts delta while preserving the store's TTL contract.
func (s *store) Decrement(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return s.Increment(ctx, key, -delta, ttl)
}

// Delete removes a key and treats an existing miss as success.
func (s *store) Delete(ctx context.Context, key string) error {
	return s.DeleteMany(ctx, key)
}

// DeleteMany removes every requested key under the store's namespace.
func (s *store) DeleteMany(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	cacheKeys := make([]string, 0, len(keys))
	for _, key := range keys {
		cacheKeys = append(cacheKeys, s.cacheKey(key))
	}
	_, err := s.command(ctx, "DEL", redis.Args{}.AddFlat(cacheKeys)...)
	return err
}

// Flush removes entries within the store's configured scope.
func (s *store) Flush(ctx context.Context) error {
	var cursor uint64
	for {
		keys, next, err := s.scan(ctx, cursor)
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if _, err := s.command(ctx, "DEL", redis.Args{}.AddFlat(keys)...); err != nil {
				return err
			}
		}
		cursor = next
		if cursor == 0 {
			return nil
		}
	}
}

// cacheKey applies the configured namespace before a key reaches the backend.
func (s *store) cacheKey(key string) string {
	return s.prefix + ":" + key
}

// Capabilities reports the optional inspection operations supported by the store.
func (s *store) Capabilities() cachecore.InspectorCapabilities {
	return cachecore.InspectorCapabilities{
		CanList:   true,
		CanRead:   true,
		CanDelete: true,
	}
}

// ListPage returns a filtered, deterministic page of inspectable cache entries.
func (s *store) ListPage(ctx context.Context, opts cachecore.ListPageOptions) (cachecore.ListPageResult, error) {
	filter := cachecore.ListFilterTerm(opts)

	var (
		cursor  uint64
		keys    []string
		scanned []string
		err     error
	)
	for {
		scanned, cursor, err = s.scan(ctx, cursor)
		if err != nil {
			return cachecore.ListPageResult{}, err
		}
		keys = append(keys, scanned...)
		if cursor == 0 {
			break
		}
	}
	entries := make([]cachecore.CacheEntry, 0, len(keys))
	cachePrefix := s.prefix + ":"
	for _, fullKey := range keys {
		key := strings.TrimPrefix(fullKey, cachePrefix)
		body, ok, err := s.Get(ctx, key)
		if err != nil || !ok {
			continue
		}
		entries = append(entries, cachecore.CacheEntry{
			Key:       key,
			SizeBytes: len(body),
		})
	}
	entries = cachecore.FilterAndSortEntries(entries, filter)
	offset, err := cachecore.DecodeOffsetCursor(opts.Cursor)
	if err != nil {
		return cachecore.ListPageResult{}, err
	}
	return cachecore.SliceEntries(entries, offset, opts.Limit), nil
}
