package cache

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/goforj/cache/cachecore"
)

// Cache provides an ergonomic cache API on top of Store.
type Cache struct {
	store       cachecore.Store
	defaultTTL  time.Duration
	observer    Observer
	lockOwner   *cacheLockOwner
	directLocks *cacheDirectLocks
}

// cacheLockOwner lazily assigns one ownership token shared by contextual Cache clones.
type cacheLockOwner struct {
	once  sync.Once
	token []byte
	err   error
}

// cacheDirectLockStatus distinguishes acquisition from held and releasing lifecycles.
type cacheDirectLockStatus uint8

const (
	cacheDirectLockAcquiring cacheDirectLockStatus = iota + 1
	cacheDirectLockHeld
	cacheDirectLockReleasing
)

// cacheDirectLocks prevents one Cache instance from overlapping ownership lifecycles for a key.
type cacheDirectLocks struct {
	mu    sync.Mutex
	locks map[string]cacheDirectLockStatus
}

// beginAcquire reserves key for one direct Cache acquisition lifecycle.
func (l *cacheDirectLocks) beginAcquire(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.locks[key]; exists {
		return false
	}
	l.locks[key] = cacheDirectLockAcquiring
	return true
}

// finishAcquire retains successful ownership and removes failed local reservations.
func (l *cacheDirectLocks) finishAcquire(key string, acquired bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if acquired {
		l.locks[key] = cacheDirectLockHeld
		return
	}
	delete(l.locks, key)
}

// beginRelease serializes release against acquisition and duplicate release calls.
func (l *cacheDirectLocks) beginRelease(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks[key] != cacheDirectLockHeld {
		return false
	}
	l.locks[key] = cacheDirectLockReleasing
	return true
}

// finishRelease forgets completed lifecycles and restores ownership after backend errors.
func (l *cacheDirectLocks) finishRelease(key string, succeeded bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if succeeded {
		delete(l.locks, key)
		return
	}
	l.locks[key] = cacheDirectLockHeld
}

// lockStore is an internal capability implemented by bundled stores for ownership-safe locks.
type lockStore interface {
	LockAcquire(ctx context.Context, key string, owner []byte, ttl time.Duration) (bool, error)
	LockRelease(ctx context.Context, key string, owner []byte) (bool, error)
}

// RateLimitStatus contains fixed-window rate limiting metadata.
// @group Rate Limiting
type RateLimitStatus struct {
	// Allowed reports whether Count is within the configured limit.
	Allowed bool
	// Count is the current fixed-window count including this request.
	Count int64
	// Remaining is the non-negative number of requests left in the window.
	Remaining int64
	// ResetAt is the next fixed-window boundary.
	ResetAt time.Time
}

// NewCache creates a cache facade bound to a concrete store.
// NewCache panics when store is nil because a cache cannot operate without its required backend.
// @group Core
//
// Example: cache from store
//
//	ctx := context.Background()
//	s := cache.NewMemoryStore(ctx)
//	c := cache.NewCache(s)
//	fmt.Println(c.Driver()) // memory
func NewCache(store cachecore.Store) *Cache {
	return NewCacheWithTTL(store, defaultCacheTTL)
}

// NewCacheWithTTL lets callers override the default TTL applied when ttl <= 0.
// NewCacheWithTTL panics when store is nil because accepting invalid wiring would defer failure to the first operation.
// @group Core
//
// Example: cache with custom default TTL
//
//	ctx := context.Background()
//	s := cache.NewMemoryStore(ctx)
//	c := cache.NewCacheWithTTL(s, 2*time.Minute)
//	fmt.Println(c.Driver(), c != nil) // memory true
func NewCacheWithTTL(store cachecore.Store, defaultTTL time.Duration) *Cache {
	if store == nil {
		panic("cache: store is required")
	}
	if defaultTTL <= 0 {
		defaultTTL = defaultCacheTTL
	}
	return &Cache{
		store:       store,
		defaultTTL:  defaultTTL,
		lockOwner:   &cacheLockOwner{},
		directLocks: &cacheDirectLocks{locks: make(map[string]cacheDirectLockStatus)},
	}
}

// WithObserver attaches an observer to receive operation events.
// WithObserver mutates c for backward compatibility and must be called during construction,
// before c is used concurrently. The observer must be safe for concurrent callbacks.
// @group Observability
//
// Example: attach observer
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	c = c.WithObserver(cache.ObserverFunc(func(ctx context.Context, event cache.CacheOpEvent) {
//		// See docs/production-guide.md for a real metrics recipe.
//		fmt.Println(event.Operation, event.Driver, event.Hit, event.Err == nil)
//		_ = ctx
//		_ = event.Key
//		_ = event.Duration
//	}))
//	_, _, _ = c.GetBytes(ctx, "profile:42")
func (c *Cache) WithObserver(o Observer) *Cache {
	c.observer = o
	return c
}

// Store returns the underlying store implementation.
// @group Core
//
// Example: access store
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	fmt.Println(c.Store().Driver()) // memory
func (c *Cache) Store() cachecore.Store {
	return c.store
}

// Driver reports the underlying store driver.
// @group Core
func (c *Cache) Driver() cachecore.Driver {
	return c.store.Driver()
}

// operationContext preserves the background default for callers that pass nil.
func operationContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Ready checks whether the underlying store is ready to serve requests.
// @group Core
//
// Example: readiness probe
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	fmt.Println(c.Ready(ctx) == nil) // true
func (c *Cache) Ready(ctx context.Context) error {
	return c.store.Ready(operationContext(ctx))
}

// GetBytes returns raw bytes for key when present.
// @group Reads
//
// Example: get bytes
//
//	ctx := context.Background()
//	s := cache.NewMemoryStore(ctx)
//	c := cache.NewCache(s)
//	_ = c.SetBytes(ctx, "user:42", []byte("Ada"), 0)
//	value, ok, _ := c.GetBytes(ctx, "user:42")
//	fmt.Println(ok, string(value)) // true Ada
func (c *Cache) GetBytes(ctx context.Context, key string) ([]byte, bool, error) {
	return c.getBytes(operationContext(ctx), key)
}

// getBytes emits the single read observation shared by direct and composed helpers.
func (c *Cache) getBytes(ctx context.Context, key string) ([]byte, bool, error) {
	start := time.Now()
	body, ok, err := c.store.Get(ctx, key)
	c.observe(ctx, "get", key, ok, err, start)
	return body, ok, err
}

// BatchGetBytes returns all found values for the provided keys.
// Missing keys are omitted from the returned map. Reads run individually.
// @group Reads
//
// Example: batch get keys
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.SetBytes(ctx, "a", []byte("1"), time.Minute)
//	_ = c.SetBytes(ctx, "b", []byte("2"), time.Minute)
//	values, err := c.BatchGetBytes(ctx, "a", "b", "missing")
//	fmt.Println(err == nil, string(values["a"]), string(values["b"])) // true 1 2
func (c *Cache) BatchGetBytes(ctx context.Context, keys ...string) (map[string][]byte, error) {
	return c.batchGetBytes(operationContext(ctx), keys...)
}

// batchGetBytes preserves per-key observation while presenting one batch result.
func (c *Cache) batchGetBytes(ctx context.Context, keys ...string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(keys))
	for _, key := range keys {
		body, ok, err := c.getBytes(ctx, key)
		if err != nil {
			return nil, err
		}
		if ok {
			out[key] = body
		}
	}
	return out, nil
}

// GetString returns a UTF-8 string value for key when present.
// @group Reads
//
// Example: get string
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.SetString(ctx, "user:42:name", "Ada", 0)
//	name, ok, _ := c.GetString(ctx, "user:42:name")
//	fmt.Println(ok, name) // true Ada
func (c *Cache) GetString(ctx context.Context, key string) (string, bool, error) {
	return c.getString(operationContext(ctx), key)
}

// getString adds string-level observation without bypassing the raw read contract.
func (c *Cache) getString(ctx context.Context, key string) (string, bool, error) {
	start := time.Now()
	body, ok, err := c.getBytes(ctx, key)
	if err != nil || !ok {
		c.observe(ctx, "get_string", key, ok, err, start)
		return "", ok, err
	}
	val := string(body)
	c.observe(ctx, "get_string", key, true, nil, start)
	return val, true, nil
}

// GetJSON decodes a JSON value into T when key exists.
// @group Reads
//
// Example: get typed JSON
//
//	type Profile struct { Name string `json:"name"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.SetJSON(ctx, "profile:42", Profile{Name: "Ada"}, time.Minute)
//	profile, ok, err := c.GetJSON[Profile](ctx, "profile:42")
//	fmt.Println(err == nil, ok, profile.Name) // true true Ada
func (c *Cache) GetJSON[T any](ctx context.Context, key string) (T, bool, error) {
	return getJSON[T](operationContext(ctx), c, key)
}

// GetJSON decodes a JSON value into T when key exists.
// It is also available as Cache.GetJSON.
// @group Reads
func GetJSON[T any](ctx context.Context, cache *Cache, key string) (T, bool, error) {
	return cache.GetJSON[T](ctx, key)
}

// getJSON keeps JSON decode errors distinct from cache misses for typed callers.
func getJSON[T any](ctx context.Context, cache *Cache, key string) (T, bool, error) {
	var zero T
	start := time.Now()
	body, ok, err := cache.getBytes(ctx, key)
	if err != nil || !ok {
		cache.observe(ctx, "get_json", key, ok, err, start)
		return zero, ok, err
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		cache.observe(ctx, "get_json", key, false, err, start)
		return zero, false, err
	}
	cache.observe(ctx, "get_json", key, true, nil, start)
	return out, true, nil
}

// Get returns a typed value for key using the default codec (JSON) when present.
// @group Reads
//
// Example: get typed values (struct + string)
//
//	type Profile struct { Name string `json:"name"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.Set(ctx, "profile:42", Profile{Name: "Ada"}, time.Minute)
//	_ = c.Set(ctx, "settings:mode", "dark", time.Minute)
//	profile, ok, err := c.Get[Profile](ctx, "profile:42")
//	mode, ok2, err2 := c.Get[string](ctx, "settings:mode")
//	fmt.Println(err == nil, ok, profile.Name, err2 == nil, ok2, mode) // true true Ada true true dark
func (c *Cache) Get[T any](ctx context.Context, key string) (T, bool, error) {
	return getValue[T](operationContext(ctx), c, key)
}

// Get returns a typed value for key using the default codec (JSON) when present.
// It is also available as Cache.Get.
// @group Reads
func Get[T any](ctx context.Context, cache *Cache, key string) (T, bool, error) {
	return cache.Get[T](ctx, key)
}

// getValue routes generic reads through the default codec without duplicating Store access.
func getValue[T any](ctx context.Context, cache *Cache, key string) (T, bool, error) {
	var zero T
	body, ok, err := cache.getBytes(ctx, key)
	if err != nil || !ok {
		return zero, ok, err
	}
	out, err := defaultValueCodec[T]().Decode(body)
	if err != nil {
		return zero, false, err
	}
	return out, true, nil
}

// SetBytes writes raw bytes to key.
// @group Writes
//
// Example: set bytes with ttl
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	fmt.Println(c.SetBytes(ctx, "token", []byte("abc"), time.Minute) == nil) // true
func (c *Cache) SetBytes(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return c.setBytes(operationContext(ctx), key, value, ttl)
}

// setBytes applies the default TTL before emitting the shared write observation.
func (c *Cache) setBytes(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	start := time.Now()
	err := c.store.Set(ctx, key, value, c.resolveTTL(ttl))
	c.observe(ctx, "set", key, false, err, start)
	return err
}

// BatchSetBytes writes each key individually using a shared TTL.
// A write failure can leave an arbitrary subset of keys updated.
// @group Writes
//
// Example: batch set keys
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	err := c.BatchSetBytes(ctx, map[string][]byte{
//		"a": []byte("1"),
//		"b": []byte("2"),
//	}, time.Minute)
//	fmt.Println(err == nil) // true
func (c *Cache) BatchSetBytes(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	return c.batchSetBytes(operationContext(ctx), values, ttl)
}

// batchSetBytes preserves the Store's per-key semantics and stops at the first failed write.
func (c *Cache) batchSetBytes(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	for key, value := range values {
		if err := c.setBytes(ctx, key, value, ttl); err != nil {
			return err
		}
	}
	return nil
}

// RefreshAheadBytes returns cached value immediately and refreshes asynchronously when near expiry.
// On miss, it computes and stores synchronously.
// @group Refresh Ahead
//
// Example: refresh ahead
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	body, err := c.RefreshAheadBytes(ctx, "dashboard:summary", time.Minute, 10*time.Second, func() ([]byte, error) {
//		return []byte("payload"), nil
//	})
//	fmt.Println(err == nil, len(body) > 0) // true true
func (c *Cache) RefreshAheadBytes(ctx context.Context, key string, ttl, refreshAhead time.Duration, fn func() ([]byte, error)) ([]byte, error) {
	return c.refreshAheadBytes(operationContext(ctx), key, ttl, refreshAhead, func(ctx context.Context) ([]byte, error) {
		if fn == nil {
			return nil, errors.New("cache refresh ahead requires a callback")
		}
		return fn()
	})
}

// refreshAheadBytes owns validation and the synchronous miss path shared by typed and byte helpers.
func (c *Cache) refreshAheadBytes(ctx context.Context, key string, ttl, refreshAhead time.Duration, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	if ttl <= 0 {
		return nil, errors.New("cache refresh ahead requires ttl > 0")
	}
	if refreshAhead <= 0 {
		return nil, errors.New("cache refresh ahead requires refreshAhead > 0")
	}
	start := time.Now()
	body, ok, err := c.getBytes(ctx, key)
	if err != nil {
		c.observe(ctx, "refresh_ahead", key, false, err, start)
		return nil, err
	}
	if ok {
		c.maybeTriggerRefreshAhead(key, ttl, refreshAhead, fn)
		c.observe(ctx, "refresh_ahead", key, true, nil, start)
		return body, nil
	}
	if fn == nil {
		err := errors.New("cache refresh ahead requires a callback")
		c.observe(ctx, "refresh_ahead", key, false, err, start)
		return nil, err
	}
	value, err := fn(ctx)
	if err != nil {
		c.observe(ctx, "refresh_ahead", key, false, err, start)
		return nil, err
	}
	if err := c.setRefreshAheadValue(ctx, key, value, ttl); err != nil {
		c.observe(ctx, "refresh_ahead", key, false, err, start)
		return nil, err
	}
	c.observe(ctx, "refresh_ahead", key, true, nil, start)
	return value, nil
}

// maybeTriggerRefreshAhead starts at most one background refresh for a near-expiry key.
func (c *Cache) maybeTriggerRefreshAhead(key string, ttl, refreshAhead time.Duration, fn func(context.Context) ([]byte, error)) {
	metaKey := key + refreshMetaSuffix
	meta, ok, err := c.getBytes(context.Background(), metaKey)
	if err != nil || !ok {
		return
	}
	expiresAt, err := strconv.ParseInt(string(meta), 10, 64)
	if err != nil {
		return
	}
	if time.Until(time.Unix(0, expiresAt)) > refreshAhead {
		return
	}
	go func() {
		lockKey := refreshLockPrefix + key
		locked, err := c.TryLock(context.Background(), lockKey, refreshAhead)
		if err != nil || !locked {
			return
		}
		defer func() { _ = c.Unlock(context.Background(), lockKey) }()
		if fn == nil {
			return
		}
		value, err := fn(context.Background())
		if err != nil {
			return
		}
		_ = c.setRefreshAheadValue(context.Background(), key, value, ttl)
	}()
}

// setRefreshAheadValue keeps value and expiration metadata on the same TTL horizon.
func (c *Cache) setRefreshAheadValue(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := c.setBytes(ctx, key, value, ttl); err != nil {
		return err
	}
	expiresAt := time.Now().Add(c.resolveTTL(ttl)).UnixNano()
	return c.setBytes(ctx, key+refreshMetaSuffix, []byte(strconv.FormatInt(expiresAt, 10)), ttl)
}

// RefreshAhead returns a typed value and refreshes asynchronously when near expiry.
// @group Refresh Ahead
//
// Example: refresh ahead typed
//
//	type Summary struct { Text string `json:"text"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	s, err := c.RefreshAhead(ctx, "dashboard:summary", time.Minute, 10*time.Second, func() (Summary, error) {
//		return Summary{Text: "ok"}, nil
//	})
//	fmt.Println(err == nil, s.Text) // true ok
func (c *Cache) RefreshAhead[T any](ctx context.Context, key string, ttl, refreshAhead time.Duration, fn func() (T, error)) (T, error) {
	return refreshAheadValue[T](operationContext(ctx), c, key, ttl, refreshAhead, func(ctx context.Context) (T, error) {
		if fn == nil {
			var zero T
			return zero, errors.New("cache refresh ahead requires a callback")
		}
		return fn()
	})
}

// RefreshAhead returns a typed value and refreshes asynchronously when near expiry.
// It is also available as Cache.RefreshAhead.
// @group Refresh Ahead
func RefreshAhead[T any](ctx context.Context, cache *Cache, key string, ttl, refreshAhead time.Duration, fn func() (T, error)) (T, error) {
	return cache.RefreshAhead[T](ctx, key, ttl, refreshAhead, fn)
}

// refreshAheadValue adapts the context-aware typed loader to the codec-based implementation.
func refreshAheadValue[T any](ctx context.Context, cache *Cache, key string, ttl, refreshAhead time.Duration, fn func(context.Context) (T, error)) (T, error) {
	return refreshAheadValueWithCodec(ctx, cache, key, ttl, refreshAhead, func() (T, error) {
		if fn == nil {
			var zero T
			return zero, errors.New("cache refresh ahead requires a callback")
		}
		return fn(ctx)
	}, defaultValueCodec[T]())
}

// RefreshAheadValueWithCodec allows custom encoding/decoding for typed refresh-ahead operations.
// @group Refresh Ahead
//
// Example: refresh ahead with a custom codec
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	codec := cache.ValueCodec[string]{
//		Encode: func(value string) ([]byte, error) { return []byte(value), nil },
//		Decode: func(body []byte) (string, error) { return string(body), nil },
//	}
//	value, err := c.RefreshAheadValueWithCodec(ctx, "status", time.Minute, 10*time.Second, func() (string, error) {
//		return "ready", nil
//	}, codec)
//	fmt.Println(err == nil, value)
//	// true ready
func (c *Cache) RefreshAheadValueWithCodec[T any](ctx context.Context, key string, ttl, refreshAhead time.Duration, fn func() (T, error), codec ValueCodec[T]) (T, error) {
	return refreshAheadValueWithCodec(ctx, c, key, ttl, refreshAhead, fn, codec)
}

// RefreshAheadValueWithCodec allows custom encoding/decoding for typed refresh-ahead operations.
// It is also available as Cache.RefreshAheadValueWithCodec.
// @group Refresh Ahead
func RefreshAheadValueWithCodec[T any](ctx context.Context, cache *Cache, key string, ttl, refreshAhead time.Duration, fn func() (T, error), codec ValueCodec[T]) (T, error) {
	return cache.RefreshAheadValueWithCodec[T](ctx, key, ttl, refreshAhead, fn, codec)
}

// refreshAheadValueWithCodec implements the shared typed refresh path.
func refreshAheadValueWithCodec[T any](ctx context.Context, cache *Cache, key string, ttl, refreshAhead time.Duration, fn func() (T, error), codec ValueCodec[T]) (T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var zero T
	body, err := cache.refreshAheadBytes(ctx, key, ttl, refreshAhead, func(ctx context.Context) ([]byte, error) {
		if fn == nil {
			return nil, errors.New("cache refresh ahead requires a callback")
		}
		val, err := fn()
		if err != nil {
			return nil, err
		}
		return codec.Encode(val)
	})
	if err != nil {
		return zero, err
	}
	out, err := codec.Decode(body)
	if err != nil {
		return zero, err
	}
	return out, nil
}

// SetString writes a string value to key.
// @group Writes
//
// Example: set string
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	fmt.Println(c.SetString(ctx, "user:42:name", "Ada", time.Minute) == nil) // true
func (c *Cache) SetString(ctx context.Context, key string, value string, ttl time.Duration) error {
	return c.setString(operationContext(ctx), key, value, ttl)
}

// setString adds string-level observation while retaining raw write semantics.
func (c *Cache) setString(ctx context.Context, key string, value string, ttl time.Duration) error {
	start := time.Now()
	err := c.setBytes(ctx, key, []byte(value), ttl)
	c.observe(ctx, "set_string", key, false, err, start)
	return err
}

// SetJSON encodes value as JSON and writes it to key.
// @group Writes
//
// Example: set typed JSON
//
//	type Settings struct { Enabled bool `json:"enabled"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	err := c.SetJSON(ctx, "settings:alerts", Settings{Enabled: true}, time.Minute)
//	fmt.Println(err == nil) // true
func (c *Cache) SetJSON[T any](ctx context.Context, key string, value T, ttl time.Duration) error {
	return setJSON[T](operationContext(ctx), c, key, value, ttl)
}

// SetJSON encodes value as JSON and writes it to key.
// It is also available as Cache.SetJSON.
// @group Writes
func SetJSON[T any](ctx context.Context, cache *Cache, key string, value T, ttl time.Duration) error {
	return cache.SetJSON[T](ctx, key, value, ttl)
}

// setJSON observes encoding failures that occur before a Store write is possible.
func setJSON[T any](ctx context.Context, cache *Cache, key string, value T, ttl time.Duration) error {
	start := time.Now()
	body, err := json.Marshal(value)
	if err != nil {
		cache.observe(ctx, "set_json", key, false, err, start)
		return err
	}
	err = cache.setBytes(ctx, key, body, ttl)
	cache.observe(ctx, "set_json", key, false, err, start)
	return err
}

// Set encodes value with the default codec (JSON) and writes it to key.
// @group Writes
//
// Example: set typed values (struct + string)
//
//	type Settings struct { Enabled bool `json:"enabled"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	err := c.Set(ctx, "settings:alerts", Settings{Enabled: true}, time.Minute)
//	err2 := c.Set(ctx, "settings:mode", "dark", time.Minute)
//	fmt.Println(err == nil, err2 == nil) // true true
func (c *Cache) Set[T any](ctx context.Context, key string, value T, ttl time.Duration) error {
	return setValue[T](operationContext(ctx), c, key, value, ttl)
}

// Set encodes value with the default codec (JSON) and writes it to key.
// It is also available as Cache.Set.
// @group Writes
func Set[T any](ctx context.Context, cache *Cache, key string, value T, ttl time.Duration) error {
	return cache.Set[T](ctx, key, value, ttl)
}

// setValue routes generic writes through the default codec.
func setValue[T any](ctx context.Context, cache *Cache, key string, value T, ttl time.Duration) error {
	body, err := defaultValueCodec[T]().Encode(value)
	if err != nil {
		return err
	}
	return cache.setBytes(ctx, key, body, ttl)
}

// Add writes value only when key is not already present.
// @group Writes
//
// Example: add once
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	created, _ := c.Add(ctx, "boot:seeded", []byte("1"), time.Hour)
//	fmt.Println(created) // true
func (c *Cache) Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	return c.add(operationContext(ctx), key, value, ttl)
}

// add applies the default TTL and reports whether the conditional write created the key.
func (c *Cache) add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	start := time.Now()
	created, err := c.store.Add(ctx, key, value, c.resolveTTL(ttl))
	c.observe(ctx, "add", key, created, err, start)
	return created, err
}

// Increment increments a numeric value and returns the result.
// @group Writes
//
// Example: increment counter
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	val, _ := c.Increment(ctx, "rate:login:42", 1, time.Minute)
//	fmt.Println(val) // 1
func (c *Cache) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return c.increment(operationContext(ctx), key, delta, ttl)
}

// increment preserves backend-native atomicity while applying the facade TTL policy.
func (c *Cache) increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	start := time.Now()
	val, err := c.store.Increment(ctx, key, delta, c.resolveTTL(ttl))
	c.observe(ctx, "increment", key, err == nil, err, start)
	return val, err
}

// Decrement decrements a numeric value and returns the result.
// @group Writes
//
// Example: decrement counter
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	val, _ := c.Decrement(ctx, "rate:login:42", 1, time.Minute)
//	fmt.Println(val) // -1
func (c *Cache) Decrement(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return c.decrement(operationContext(ctx), key, delta, ttl)
}

// decrement preserves backend-native atomicity while applying the facade TTL policy.
func (c *Cache) decrement(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	start := time.Now()
	val, err := c.store.Decrement(ctx, key, delta, c.resolveTTL(ttl))
	c.observe(ctx, "decrement", key, err == nil, err, start)
	return val, err
}

// RateLimit increments a fixed-window counter and returns allowance metadata.
// @group Rate Limiting
//
// Example: fixed-window rate limit metadata
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	res, err := c.RateLimit(ctx, "rl:api:ip:1.2.3.4", 100, time.Minute)
//	fmt.Println(err == nil, res.Allowed, res.Count, res.Remaining, !res.ResetAt.IsZero())
//	// true true 1 99 true
func (c *Cache) RateLimit(ctx context.Context, key string, limit int64, window time.Duration) (RateLimitStatus, error) {
	return c.rateLimit(operationContext(ctx), key, limit, window)
}

// rateLimit derives a fixed-window bucket before using the Store's atomic increment primitive.
func (c *Cache) rateLimit(ctx context.Context, key string, limit int64, window time.Duration) (RateLimitStatus, error) {
	if limit <= 0 {
		return RateLimitStatus{}, errors.New("cache rate limit requires limit > 0")
	}
	if window <= 0 {
		return RateLimitStatus{}, errors.New("cache rate limit requires window > 0")
	}

	now := time.Now()
	bucket := now.UnixNano() / window.Nanoseconds()
	bucketKey := fmt.Sprintf("%s:%d", key, bucket)
	count, err := c.increment(ctx, bucketKey, 1, window)
	if err != nil {
		return RateLimitStatus{}, err
	}
	remaining := limit - count
	if remaining < 0 {
		remaining = 0
	}
	resetAt := time.Unix(0, (bucket+1)*window.Nanoseconds())
	return RateLimitStatus{
		Allowed:   count <= limit,
		Count:     count,
		Remaining: remaining,
		ResetAt:   resetAt,
	}, nil
}

// TryLock acquires a short-lived lock key when this Cache instance has no active lifecycle for it.
// @group Locking
//
// Example: try lock
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	locked, _ := c.TryLock(ctx, "job:sync", 10*time.Second)
//	fmt.Println(locked) // true
//	if locked {
//		_ = c.Unlock(ctx, "job:sync")
//	}
func (c *Cache) TryLock(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return c.tryLock(operationContext(ctx), key, ttl)
}

// tryLock binds direct lock calls to the Cache instance so stale instances cannot release a successor's lock.
func (c *Cache) tryLock(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	owner, err := c.lockOwnerToken()
	if err != nil {
		return false, err
	}
	if !c.usesDirectLockLifecycle() {
		return c.tryLockOwned(ctx, key, owner, ttl)
	}
	if !c.directLocks.beginAcquire(key) {
		c.observe(ctx, "try_lock", key, false, nil, time.Now())
		return false, nil
	}
	locked, err := c.tryLockOwned(ctx, key, owner, ttl)
	c.directLocks.finishAcquire(key, err == nil && locked)
	return locked, err
}

// tryLockOwned acquires a lock using owner as the release identity.
func (c *Cache) tryLockOwned(ctx context.Context, key string, owner []byte, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return false, errors.New("cache try lock requires ttl > 0")
	}
	start := time.Now()
	var created bool
	var err error
	if store, ok := c.store.(lockStore); ok {
		created, err = store.LockAcquire(ctx, lockPrefix+key, owner, ttl)
	} else {
		created, err = c.store.Add(ctx, lockPrefix+key, owner, ttl)
	}
	c.observe(ctx, "try_lock", key, created, err, start)
	return created, err
}

// Lock waits until this Cache instance and the backend can begin a lock lifecycle or timeout elapses.
// @group Locking
//
// Example: lock with timeout
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	locked, err := c.Lock(ctx, "job:sync", 10*time.Second, time.Second)
//	fmt.Println(err == nil, locked) // true true
//	if locked {
//		_ = c.Unlock(ctx, "job:sync")
//	}
func (c *Cache) Lock(ctx context.Context, key string, ttl, timeout time.Duration) (bool, error) {
	ctx = operationContext(ctx)
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return c.lock(ctx, key, ttl, defaultLockRetryInterval)
}

// lock retries conditional acquisition until success or context cancellation.
func (c *Cache) lock(ctx context.Context, key string, ttl, retryInterval time.Duration) (bool, error) {
	start := time.Now()
	owner, err := c.lockOwnerToken()
	if err != nil {
		return false, err
	}
	if !c.usesDirectLockLifecycle() {
		return c.lockOwned(ctx, key, owner, ttl, retryInterval)
	}
	if retryInterval <= 0 {
		retryInterval = defaultLockRetryInterval
	}
	for !c.directLocks.beginAcquire(key) {
		select {
		case <-ctx.Done():
			err := ctx.Err()
			c.observe(ctx, "lock", key, false, err, start)
			return false, err
		case <-time.After(retryInterval):
		}
	}
	locked, err := c.lockOwnedSince(ctx, key, owner, ttl, retryInterval, start)
	c.directLocks.finishAcquire(key, err == nil && locked)
	return locked, err
}

// lockOwned retries acquisition while preserving one owner identity across attempts.
func (c *Cache) lockOwned(ctx context.Context, key string, owner []byte, ttl, retryInterval time.Duration) (bool, error) {
	return c.lockOwnedSince(ctx, key, owner, ttl, retryInterval, time.Now())
}

// lockOwnedSince includes any local lifecycle wait in the final lock observation duration.
func (c *Cache) lockOwnedSince(ctx context.Context, key string, owner []byte, ttl, retryInterval time.Duration, start time.Time) (bool, error) {
	if retryInterval <= 0 {
		retryInterval = defaultLockRetryInterval
	}
	for {
		locked, err := c.tryLockOwned(ctx, key, owner, ttl)
		if err != nil {
			c.observe(ctx, "lock", key, false, err, start)
			return false, err
		}
		if locked {
			c.observe(ctx, "lock", key, true, nil, start)
			return true, nil
		}
		select {
		case <-ctx.Done():
			err := ctx.Err()
			c.observe(ctx, "lock", key, false, err, start)
			return false, err
		case <-time.After(retryInterval):
		}
	}
}

// Unlock closes this Cache instance's lifecycle and releases the key only while it still owns the backend lock.
// @group Locking
//
// Example: unlock key
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	locked, _ := c.TryLock(ctx, "job:sync", 10*time.Second)
//	if locked {
//		_ = c.Unlock(ctx, "job:sync")
//	}
func (c *Cache) Unlock(ctx context.Context, key string) error {
	return c.unlock(operationContext(ctx), key)
}

// unlock derives the same namespaced key as acquisition so release cannot target a different lock.
func (c *Cache) unlock(ctx context.Context, key string) error {
	if !c.usesDirectLockLifecycle() {
		owner, err := c.lockOwnerToken()
		if err != nil {
			return err
		}
		return c.unlockOwned(ctx, key, owner)
	}
	if !c.directLocks.beginRelease(key) {
		c.observe(ctx, "unlock", key, false, nil, time.Now())
		return nil
	}
	owner, err := c.lockOwnerToken()
	if err != nil {
		c.directLocks.finishRelease(key, false)
		return err
	}
	err = c.unlockOwned(ctx, key, owner)
	c.directLocks.finishRelease(key, err == nil)
	return err
}

// usesDirectLockLifecycle preserves the null store's intentional admit-every-call behavior.
func (c *Cache) usesDirectLockLifecycle() bool {
	return c.store.Driver() != cachecore.DriverNull
}

// unlockOwned releases only the lock that still contains owner on capable stores.
func (c *Cache) unlockOwned(ctx context.Context, key string, owner []byte) error {
	start := time.Now()
	released := false
	var err error
	if store, ok := c.store.(lockStore); ok {
		released, err = store.LockRelease(ctx, lockPrefix+key, owner)
	} else {
		err = c.store.Delete(ctx, lockPrefix+key)
		released = err == nil
	}
	c.observe(ctx, "unlock", key, released && err == nil, err, start)
	return err
}

// lockOwnerToken returns the stable ownership identity for direct Cache lock calls.
func (c *Cache) lockOwnerToken() ([]byte, error) {
	if c.lockOwner == nil {
		c.lockOwner = &cacheLockOwner{}
	}
	c.lockOwner.once.Do(func() {
		c.lockOwner.token, c.lockOwner.err = newLockOwnerToken()
	})
	return c.lockOwner.token, c.lockOwner.err
}

// newLockOwnerToken creates an opaque identity that cannot collide across processes in normal operation.
func newLockOwnerToken() ([]byte, error) {
	return newLockOwnerTokenFrom(rand.Reader)
}

// newLockOwnerTokenFrom makes entropy failures directly testable without replacing process globals.
func newLockOwnerTokenFrom(source io.Reader) ([]byte, error) {
	token := make([]byte, 32)
	if _, err := io.ReadFull(source, token); err != nil {
		return nil, fmt.Errorf("create cache lock owner: %w", err)
	}
	return token, nil
}

// PullBytes reads a value and then deletes its key. The operations are separate.
// Concurrent readers can receive the same value.
// @group Invalidation
//
// Example: pull and delete
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.SetString(ctx, "preview:banner:42", "abc", time.Minute)
//	body, ok, _ := c.PullBytes(ctx, "preview:banner:42")
//	fmt.Println(ok, string(body)) // true abc
func (c *Cache) PullBytes(ctx context.Context, key string) ([]byte, bool, error) {
	return c.pullBytes(operationContext(ctx), key)
}

// pullBytes deletes only after a successful hit so misses and read failures remain non-destructive.
func (c *Cache) pullBytes(ctx context.Context, key string) ([]byte, bool, error) {
	start := time.Now()
	body, ok, err := c.getBytes(ctx, key)
	if err != nil || !ok {
		c.observe(ctx, "pull", key, ok, err, start)
		return nil, ok, err
	}
	if err := c.delete(ctx, key); err != nil {
		c.observe(ctx, "pull", key, false, err, start)
		return nil, false, err
	}
	c.observe(ctx, "pull", key, true, nil, start)
	return body, true, nil
}

// Pull reads a typed JSON value and then deletes its key. The operations are separate.
// @group Invalidation
//
// Example: pull typed value
//
//	type Token struct { Value string `json:"value"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.Set(ctx, "preview:banner:42", Token{Value: "abc"}, time.Minute)
//	tok, ok, err := c.Pull[Token](ctx, "preview:banner:42")
//	fmt.Println(err == nil, ok, tok.Value) // true true abc
func (c *Cache) Pull[T any](ctx context.Context, key string) (T, bool, error) {
	return pullValue[T](operationContext(ctx), c, key)
}

// Pull reads a typed JSON value and then deletes its key. The operations are separate.
// It is also available as Cache.Pull.
// @group Invalidation
func Pull[T any](ctx context.Context, cache *Cache, key string) (T, bool, error) {
	return cache.Pull[T](ctx, key)
}

// pullValue decodes only after the raw pull has completed successfully.
func pullValue[T any](ctx context.Context, cache *Cache, key string) (T, bool, error) {
	var zero T
	body, ok, err := cache.pullBytes(ctx, key)
	if err != nil || !ok {
		return zero, ok, err
	}
	out, err := defaultValueCodec[T]().Decode(body)
	if err != nil {
		return zero, false, err
	}
	return out, true, nil
}

// Delete removes a single key.
// @group Invalidation
//
// Example: delete key
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.SetBytes(ctx, "a", []byte("1"), time.Minute)
//	fmt.Println(c.Delete(ctx, "a") == nil) // true
func (c *Cache) Delete(ctx context.Context, key string) error {
	return c.delete(operationContext(ctx), key)
}

// delete emits the single invalidation observation shared by direct and composed helpers.
func (c *Cache) delete(ctx context.Context, key string) error {
	start := time.Now()
	err := c.store.Delete(ctx, key)
	c.observe(ctx, "delete", key, err == nil, err, start)
	return err
}

// DeleteMany removes multiple keys.
// @group Invalidation
//
// Example: delete many keys
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	fmt.Println(c.DeleteMany(ctx, "a", "b") == nil) // true
func (c *Cache) DeleteMany(ctx context.Context, keys ...string) error {
	return c.deleteMany(operationContext(ctx), keys...)
}

// deleteMany emits one logical event per requested key while using the backend batch operation once.
func (c *Cache) deleteMany(ctx context.Context, keys ...string) error {
	start := time.Now()
	err := c.store.DeleteMany(ctx, keys...)
	for _, key := range keys {
		c.observe(ctx, "delete_many", key, err == nil, err, start)
	}
	return err
}

// Flush clears all keys for this store scope.
// @group Invalidation
//
// Example: flush all keys
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	_ = c.SetBytes(ctx, "a", []byte("1"), time.Minute)
//	fmt.Println(c.Flush(ctx) == nil) // true
func (c *Cache) Flush(ctx context.Context) error {
	return c.flush(operationContext(ctx))
}

// flush observes scoped invalidation without inventing a synthetic cache key.
func (c *Cache) flush(ctx context.Context) error {
	start := time.Now()
	err := c.store.Flush(ctx)
	c.observe(ctx, "flush", "", err == nil, err, start)
	return err
}

// RememberBytes returns a cached value or computes and stores it on a miss.
// Concurrent misses can each run the callback.
// @group Read Through
//
// Example: remember bytes
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	data, err := c.RememberBytes(ctx, "dashboard:summary", time.Minute, func() ([]byte, error) {
//		return []byte("payload"), nil
//	})
//	fmt.Println(err == nil, string(data)) // true payload
func (c *Cache) RememberBytes(ctx context.Context, key string, ttl time.Duration, fn func() ([]byte, error)) ([]byte, error) {
	return c.rememberBytes(operationContext(ctx), key, ttl, func(ctx context.Context) ([]byte, error) {
		if fn == nil {
			return nil, errors.New("cache remember requires a callback")
		}
		return fn()
	})
}

const staleSuffix = ":__stale"
const lockPrefix = "__lock:"
const defaultLockRetryInterval = 25 * time.Millisecond
const refreshMetaSuffix = ":__refresh_exp"
const refreshLockPrefix = "__refresh_lock:"

// RememberStaleBytes returns a fresh value when available, otherwise computes and caches it.
// If computing fails and a stale value exists, it returns the stale value.
// The returned bool is true when a stale fallback was used.
// @group Read Through
//
// Example: stale fallback on upstream failure
//
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	body, usedStale, err := c.RememberStaleBytes(ctx, "profile:42", time.Minute, 10*time.Minute, func() ([]byte, error) {
//		return []byte(`{"name":"Ada"}`), nil
//	})
//	fmt.Println(err == nil, usedStale, len(body) > 0)
func (c *Cache) RememberStaleBytes(ctx context.Context, key string, ttl, staleTTL time.Duration, fn func() ([]byte, error)) ([]byte, bool, error) {
	return c.rememberStaleBytes(operationContext(ctx), key, ttl, staleTTL, func(ctx context.Context) ([]byte, error) {
		if fn == nil {
			return nil, errors.New("cache remember stale requires a callback")
		}
		return fn()
	})
}

// rememberStaleBytes keeps stale fallback reads behind loader failure so fresh misses do not mask upstream success.
func (c *Cache) rememberStaleBytes(ctx context.Context, key string, ttl, staleTTL time.Duration, fn func(context.Context) ([]byte, error)) ([]byte, bool, error) {
	start := time.Now()
	staleKey := key + staleSuffix

	body, ok, err := c.getBytes(ctx, key)
	if err != nil {
		c.observe(ctx, "remember_stale", key, false, err, start)
		return nil, false, err
	}
	if ok {
		c.observe(ctx, "remember_stale", key, true, nil, start)
		return body, false, nil
	}
	if fn == nil {
		err := errors.New("cache remember stale requires a callback")
		c.observe(ctx, "remember_stale", key, false, err, start)
		return nil, false, err
	}

	value, err := fn(ctx)
	if err == nil {
		if err := c.setBytes(ctx, key, value, ttl); err != nil {
			c.observe(ctx, "remember_stale", key, false, err, start)
			return nil, false, err
		}
		if staleTTL <= 0 {
			staleTTL = ttl
		}
		if staleTTL > 0 {
			_ = c.setBytes(ctx, staleKey, value, staleTTL)
		}
		c.observe(ctx, "remember_stale", key, true, nil, start)
		return value, false, nil
	}

	staleBody, staleOK, staleErr := c.getBytes(ctx, staleKey)
	if staleErr == nil && staleOK {
		c.observe(ctx, "remember_stale", key, true, nil, start)
		return staleBody, true, nil
	}
	if staleErr != nil {
		err = errors.Join(err, staleErr)
	}
	c.observe(ctx, "remember_stale", key, false, err, start)
	return nil, false, err
}

// rememberBytes implements the shared read-through sequence for byte and typed helpers.
func (c *Cache) rememberBytes(ctx context.Context, key string, ttl time.Duration, fn func(context.Context) ([]byte, error)) ([]byte, error) {
	start := time.Now()
	body, ok, err := c.getBytes(ctx, key)
	if err != nil {
		c.observe(ctx, "remember", key, ok, err, start)
		return nil, err
	}
	if ok {
		c.observe(ctx, "remember", key, true, nil, start)
		return body, nil
	}
	if fn == nil {
		err := errors.New("cache remember requires a callback")
		c.observe(ctx, "remember", key, false, err, start)
		return nil, err
	}
	body, err = fn(ctx)
	if err != nil {
		c.observe(ctx, "remember", key, false, err, start)
		return nil, err
	}
	if err := c.setBytes(ctx, key, body, ttl); err != nil {
		c.observe(ctx, "remember", key, false, err, start)
		return nil, err
	}
	c.observe(ctx, "remember", key, true, nil, start)
	return body, nil
}

// RememberStale returns a typed value with stale fallback semantics using JSON encoding by default.
// @group Read Through
//
// Example: remember stale typed
//
//	type Profile struct { Name string `json:"name"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	profile, usedStale, err := c.RememberStale(ctx, "profile:42", time.Minute, 10*time.Minute, func() (Profile, error) {
//		return Profile{Name: "Ada"}, nil
//	})
//	fmt.Println(err == nil, usedStale, profile.Name) // true false Ada
func (c *Cache) RememberStale[T any](ctx context.Context, key string, ttl, staleTTL time.Duration, fn func() (T, error)) (T, bool, error) {
	return rememberStaleValue[T](operationContext(ctx), c, key, ttl, staleTTL, func(ctx context.Context) (T, error) {
		if fn == nil {
			var zero T
			return zero, errors.New("cache remember stale requires a callback")
		}
		return fn()
	})
}

// RememberStale returns a typed value with stale fallback semantics using JSON encoding by default.
// It is also available as Cache.RememberStale.
// @group Read Through
func RememberStale[T any](ctx context.Context, cache *Cache, key string, ttl, staleTTL time.Duration, fn func() (T, error)) (T, bool, error) {
	return cache.RememberStale[T](ctx, key, ttl, staleTTL, fn)
}

// Remember is the ergonomic, typed remember helper using JSON encoding by default.
// @group Read Through
//
// Example: remember typed value
//
//	type Profile struct { Name string `json:"name"` }
//	ctx := context.Background()
//	c := cache.NewCache(cache.NewMemoryStore(ctx))
//	profile, err := c.Remember(ctx, "profile:42", time.Minute, func() (Profile, error) {
//		return Profile{Name: "Ada"}, nil
//	})
//	fmt.Println(err == nil, profile.Name) // true Ada
func (c *Cache) Remember[T any](ctx context.Context, key string, ttl time.Duration, fn func() (T, error)) (T, error) {
	return rememberValue[T](operationContext(ctx), c, key, ttl, func(context.Context) (T, error) {
		if fn == nil {
			var zero T
			return zero, errors.New("cache remember requires a callback")
		}
		return fn()
	})
}

// Remember is the ergonomic, typed remember helper using JSON encoding by default.
// It is also available as Cache.Remember.
// @group Read Through
func Remember[T any](ctx context.Context, cache *Cache, key string, ttl time.Duration, fn func() (T, error)) (T, error) {
	return cache.Remember[T](ctx, key, ttl, fn)
}

// rememberValue adapts a context-aware loader to the default typed codec.
func rememberValue[T any](ctx context.Context, cache *Cache, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	return rememberValueWithCodecContext(ctx, cache, key, ttl, func() (T, error) {
		if fn == nil {
			var zero T
			return zero, errors.New("cache remember requires a callback")
		}
		return fn(ctx)
	}, defaultValueCodec[T]())
}

// ValueCodec defines how to encode/decode typed values for helper operations.
type ValueCodec[T any] struct {
	// Encode serializes a typed value for storage.
	Encode func(T) ([]byte, error)
	// Decode deserializes stored bytes into a typed value.
	Decode func([]byte) (T, error)
}

// defaultValueCodec uses JSON to encode/decode values.
func defaultValueCodec[T any]() ValueCodec[T] {
	return ValueCodec[T]{
		Encode: func(v T) ([]byte, error) { return json.Marshal(v) },
		Decode: func(b []byte) (T, error) {
			var out T
			err := json.Unmarshal(b, &out)
			return out, err
		},
	}
}

// rememberValueWithCodecContext keeps custom serialization on the same read-through sequence.
func rememberValueWithCodecContext[T any](ctx context.Context, cache *Cache, key string, ttl time.Duration, fn func() (T, error), codec ValueCodec[T]) (T, error) {
	var zero T
	body, ok, err := cache.getBytes(ctx, key)
	if err != nil {
		return zero, err
	}
	if ok {
		return codec.Decode(body)
	}
	if fn == nil {
		return zero, errors.New("cache remember value requires a callback")
	}
	val, err := fn()
	if err != nil {
		return zero, err
	}
	encoded, err := codec.Encode(val)
	if err != nil {
		return zero, err
	}
	if err := cache.setBytes(ctx, key, encoded, ttl); err != nil {
		return zero, err
	}
	return val, nil
}

// rememberStaleValueWithCodecContext keeps custom serialization on the byte-level stale fallback contract.
func rememberStaleValueWithCodecContext[T any](ctx context.Context, cache *Cache, key string, ttl, staleTTL time.Duration, fn func() (T, error), codec ValueCodec[T]) (T, bool, error) {
	var zero T
	body, stale, err := cache.rememberStaleBytes(ctx, key, ttl, staleTTL, func(ctx context.Context) ([]byte, error) {
		if fn == nil {
			return nil, errors.New("cache remember stale requires a callback")
		}
		val, err := fn()
		if err != nil {
			return nil, err
		}
		return codec.Encode(val)
	})
	if err != nil {
		return zero, stale, err
	}
	out, err := codec.Decode(body)
	if err != nil {
		return zero, stale, err
	}
	return out, stale, nil
}

// rememberStaleValue adapts a context-aware loader to the default stale-value codec.
func rememberStaleValue[T any](ctx context.Context, cache *Cache, key string, ttl, staleTTL time.Duration, fn func(context.Context) (T, error)) (T, bool, error) {
	return rememberStaleValueWithCodecContext(ctx, cache, key, ttl, staleTTL, func() (T, error) {
		if fn == nil {
			var zero T
			return zero, errors.New("cache remember stale requires a callback")
		}
		return fn(ctx)
	}, defaultValueCodec[T]())
}

// resolveTTL gives convenience operations one consistent fallback policy.
func (c *Cache) resolveTTL(ttl time.Duration) time.Duration {
	if ttl > 0 {
		return ttl
	}
	return c.defaultTTL
}

// observe keeps the optional hook off the hot path when no observer is configured.
func (c *Cache) observe(ctx context.Context, op, key string, hit bool, err error, start time.Time) {
	if c.observer == nil {
		return
	}
	c.observer.OnCacheOp(ctx, CacheOpEvent{
		Operation: op,
		Key:       key,
		Hit:       hit,
		Err:       err,
		Duration:  time.Since(start),
		Driver:    c.Driver(),
	})
}
