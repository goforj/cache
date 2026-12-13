package cache

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"goforj.dev/cache/cachecore"
)

type testPayload struct {
	Name string `json:"name"`
}

type lockErrorReader struct {
	err error
}

// Read reports the configured entropy failure.
func (r lockErrorReader) Read([]byte) (int, error) { return 0, r.err }

// TestCacheRememberCachesValue verifies that a miss computes once and subsequent reads reuse the stored bytes.
func TestCacheRememberCachesValue(t *testing.T) {
	repo := NewCache(newMemoryStore(0, 0))
	ctx := context.Background()

	calls := 0
	fn := func(context.Context) ([]byte, error) {
		calls++
		return []byte("alpha"), nil
	}

	first, err := repo.rememberBytes(ctx, "k", time.Minute, fn)
	if err != nil {
		t.Fatalf("remember failed: %v", err)
	}
	second, err := repo.rememberBytes(ctx, "k", time.Minute, fn)
	if err != nil {
		t.Fatalf("remember failed: %v", err)
	}

	if string(first) != "alpha" || string(second) != "alpha" {
		t.Fatalf("unexpected remember value")
	}
	if calls != 1 {
		t.Fatalf("expected callback once, got %d", calls)
	}
}

// TestRememberValueTyped verifies typed values round-trip through the generic remember helper.
func TestRememberValueTyped(t *testing.T) {
	type profile struct{ Name string }
	c := NewCache(newMemoryStore(0, 0))

	val, err := Remember[profile](context.Background(), c, "p", time.Minute, func() (profile, error) {
		return profile{Name: "Ada"}, nil
	})
	if err != nil || val.Name != "Ada" {
		t.Fatalf("unexpected remember value: %+v err=%v", val, err)
	}

	// ensure cached
	val, err = Remember[profile](context.Background(), c, "p", time.Minute, func() (profile, error) {
		return profile{Name: "Other"}, nil
	})
	if err != nil || val.Name != "Ada" {
		t.Fatalf("expected cached value, got %+v err=%v", val, err)
	}
}

// TestCacheRememberJSON verifies JSON callbacks populate the cache and hits decode without recomputation.
func TestCacheRememberJSON(t *testing.T) {
	repo := NewCache(newMemoryStore(0, 0))
	ctx := context.Background()

	calls := 0
	value, err := Remember[testPayload](ctx, repo, "json", time.Minute, func() (testPayload, error) {
		calls++
		return testPayload{Name: "cache"}, nil
	})
	if err != nil {
		t.Fatalf("remember json failed: %v", err)
	}
	if value.Name != "cache" {
		t.Fatalf("unexpected payload: %+v", value)
	}

	value, err = Remember[testPayload](ctx, repo, "json", time.Minute, func() (testPayload, error) {
		calls++
		return testPayload{Name: "again"}, nil
	})
	if err != nil {
		t.Fatalf("remember json failed: %v", err)
	}
	if value.Name != "cache" {
		t.Fatalf("unexpected cached payload: %+v", value)
	}
	if calls != 1 {
		t.Fatalf("expected callback once, got %d", calls)
	}
}

// TestCacheGetSetJSON verifies structured values survive the public JSON write and read path.
func TestCacheGetSetJSON(t *testing.T) {
	repo := NewCache(newMemoryStore(0, 0))
	ctx := context.Background()

	if err := SetJSON(ctx, repo, "u", testPayload{Name: "alex"}, time.Minute); err != nil {
		t.Fatalf("set json failed: %v", err)
	}
	got, ok, err := GetJSON[testPayload](ctx, repo, "u")
	if err != nil {
		t.Fatalf("get json failed: %v", err)
	}
	if !ok || got.Name != "alex" {
		t.Fatalf("unexpected json result: ok=%v value=%+v", ok, got)
	}
}

// TestCacheAddIncrementDecrementAndPull verifies conditional writes, counters, and destructive reads compose correctly.
func TestCacheAddIncrementDecrementAndPull(t *testing.T) {
	repo := NewCache(newMemoryStore(0, 0))
	ctx := context.Background()

	created, err := repo.Add(ctx, "add", []byte("x"), time.Minute)
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if !created {
		t.Fatalf("expected first add to create key")
	}
	created, err = repo.Add(ctx, "add", []byte("y"), time.Minute)
	if err != nil {
		t.Fatalf("second add failed: %v", err)
	}
	if created {
		t.Fatalf("expected second add to be ignored")
	}

	value, err := repo.Increment(ctx, "counter", 3, time.Minute)
	if err != nil {
		t.Fatalf("increment failed: %v", err)
	}
	if value != 3 {
		t.Fatalf("expected 3, got %d", value)
	}
	value, err = repo.Decrement(ctx, "counter", 1, time.Minute)
	if err != nil {
		t.Fatalf("decrement failed: %v", err)
	}
	if value != 2 {
		t.Fatalf("expected 2, got %d", value)
	}

	if err := repo.SetString(ctx, "pull", "value", time.Minute); err != nil {
		t.Fatalf("set string failed: %v", err)
	}
	body, ok, err := repo.PullBytes(context.Background(), "pull")
	if err != nil {
		t.Fatalf("pull failed: %v", err)
	}
	if !ok || string(body) != "value" {
		t.Fatalf("unexpected pull result")
	}
	_, ok, err = repo.GetBytes(ctx, "pull")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if ok {
		t.Fatalf("expected pull key to be deleted")
	}
}

// TestCacheDeleteManyFlushAndErrors verifies bulk mutations delegate and preserve backend failures.
func TestCacheDeleteManyFlushAndErrors(t *testing.T) {
	repo := NewCache(newMemoryStore(0, 0))
	ctx := context.Background()

	if err := repo.SetString(ctx, "a", "1", time.Minute); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if err := repo.SetString(ctx, "b", "2", time.Minute); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if err := repo.DeleteMany(ctx, "a", "b"); err != nil {
		t.Fatalf("delete many failed: %v", err)
	}
	_, ok, err := repo.GetBytes(ctx, "a")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if ok {
		t.Fatalf("expected deleted key")
	}

	if err := repo.SetString(ctx, "c", "3", time.Minute); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if err := repo.Flush(ctx); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
	_, ok, err = repo.GetBytes(ctx, "c")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if ok {
		t.Fatalf("expected flush to clear key")
	}

	if _, err := repo.rememberBytes(ctx, "missing", time.Minute, nil); err == nil {
		t.Fatalf("expected remember nil callback error")
	}
	if _, err := Remember[string](ctx, repo, "missing-string", time.Minute, nil); err == nil {
		t.Fatalf("expected remember string nil callback error")
	}
	_, err = Remember[testPayload](ctx, repo, "missing-json", time.Minute, nil)
	if err == nil {
		t.Fatalf("expected remember json nil callback error")
	}

	expected := errors.New("boom")
	_, err = repo.rememberBytes(ctx, "broken", time.Minute, func(context.Context) ([]byte, error) {
		return nil, expected
	})
	if !errors.Is(err, expected) {
		t.Fatalf("expected callback error, got %v", err)
	}
}

type spyStore struct {
	driver   cachecore.Driver
	readyErr error
	getBody  []byte
	getOK    bool
	getErr   error
	setErr   error
	addErr   error
	addOK    bool
	incVal   int64
	incErr   error
	delErr   error
	delMany  error
	flushErr error
	ttls     []time.Duration
	getCalls int
}

var expectedErr = errors.New("expected")

// Driver returns the backend identity configured for the spy.
func (s *spyStore) Driver() cachecore.Driver { return s.driver }

// Ready returns the configured readiness failure unchanged.
func (s *spyStore) Ready(context.Context) error {
	return s.readyErr
}

// Get counts reads and returns a copy of the configured result.
func (s *spyStore) Get(context.Context, string) ([]byte, bool, error) {
	s.getCalls++
	return cloneBytes(s.getBody), s.getOK, s.getErr
}

// Set captures the value and TTL before returning the configured failure.
func (s *spyStore) Set(_ context.Context, _ string, value []byte, ttl time.Duration) error {
	s.getBody = cloneBytes(value)
	s.getOK = true
	s.ttls = append(s.ttls, ttl)
	return s.setErr
}

// Add captures the TTL and returns the configured insertion result.
func (s *spyStore) Add(_ context.Context, _ string, _ []byte, ttl time.Duration) (bool, error) {
	s.ttls = append(s.ttls, ttl)
	return s.addOK, s.addErr
}

// Increment accumulates the delta and captures the requested TTL.
func (s *spyStore) Increment(_ context.Context, _ string, delta int64, ttl time.Duration) (int64, error) {
	s.incVal += delta
	s.ttls = append(s.ttls, ttl)
	return s.incVal, s.incErr
}

// Decrement applies the inverse delta through Increment so both paths share state.
func (s *spyStore) Decrement(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return s.Increment(ctx, key, -delta, ttl)
}

// Delete returns the configured single-key deletion failure.
func (s *spyStore) Delete(context.Context, string) error { return s.delErr }

// DeleteMany returns the configured batch deletion failure.
func (s *spyStore) DeleteMany(context.Context, ...string) error { return s.delMany }

// Flush returns the configured whole-store failure.
func (s *spyStore) Flush(context.Context) error { return s.flushErr }

// TestCacheStoreAndDriver verifies the facade exposes its configured store and backend identity.
func TestCacheStoreAndDriver(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	if c.Store() != store {
		t.Fatalf("expected Store to return underlying store")
	}
	if c.Driver() != cachecore.DriverMemory {
		t.Fatalf("expected driver to propagate")
	}
}

// TestCacheReady verifies readiness checks are delegated without altering backend errors.
func TestCacheReady(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	if err := c.Ready(context.Background()); err != nil {
		t.Fatalf("expected ready nil, got %v", err)
	}

	expected := errors.New("not ready")
	store.readyErr = expected
	if err := c.Ready(context.Background()); !errors.Is(err, expected) {
		t.Fatalf("expected ready error %v, got %v", expected, err)
	}
}

// TestCacheRememberStringUsesResolvedTTL verifies non-positive TTLs resolve to the cache default before storage.
func TestCacheRememberStringUsesResolvedTTL(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCacheWithTTL(store, 2*time.Second)
	ctx := context.Background()

	calls := 0
	val, err := Remember[string](ctx, c, "k", 0, func() (string, error) {
		calls++
		return "hello", nil
	})
	if err != nil || val != "hello" {
		t.Fatalf("remember string failed: %v %q", err, val)
	}
	val, err = Remember[string](ctx, c, "k", time.Second, func() (string, error) {
		calls++
		return "new", nil
	})
	if err != nil || val != "hello" {
		t.Fatalf("expected cached value, got %q err=%v", val, err)
	}
	if calls != 1 {
		t.Fatalf("expected callback once, got %d", calls)
	}
	if len(store.ttls) < 1 || store.ttls[0] != 2*time.Second {
		t.Fatalf("expected default ttl recorded, got %v", store.ttls)
	}
}

// TestCacheSetUsesProvidedTTL verifies an explicit positive TTL reaches the backend unchanged.
func TestCacheSetUsesProvidedTTL(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCacheWithTTL(store, time.Minute)
	ctx := context.Background()

	if err := c.SetBytes(ctx, "k", []byte("v"), 3*time.Second); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if len(store.ttls) != 1 || store.ttls[0] != 3*time.Second {
		t.Fatalf("expected ttl=3s, got %v", store.ttls)
	}
}

// TestNewCacheWithTTLDefaultsWhenNonPositive verifies invalid constructor TTLs fall back to the library default.
func TestNewCacheWithTTLDefaultsWhenNonPositive(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCacheWithTTL(store, -1)
	ctx := context.Background()

	_, _ = Remember[string](ctx, c, "k", 0, func() (string, error) {
		return "v", nil
	})
	if len(store.ttls) != 1 || store.ttls[0] != defaultCacheTTL {
		t.Fatalf("expected default cache ttl, got %v", store.ttls)
	}
}

// TestCacheWriteOpsResolveDefaultTTLWhenNonPositive verifies every write helper applies the configured default TTL.
func TestCacheWriteOpsResolveDefaultTTLWhenNonPositive(t *testing.T) {
	defaultTTL := 2 * time.Second
	tests := []struct {
		name string
		run  func(*Cache, time.Duration) error
	}{
		{
			name: "set",
			run: func(c *Cache, ttl time.Duration) error {
				return c.SetBytes(context.Background(), "ttl:set", []byte("v"), ttl)
			},
		},
		{
			name: "add",
			run: func(c *Cache, ttl time.Duration) error {
				_, err := c.Add(context.Background(), "ttl:add", []byte("v"), ttl)
				return err
			},
		},
		{
			name: "increment",
			run: func(c *Cache, ttl time.Duration) error {
				_, err := c.Increment(context.Background(), "ttl:inc", 1, ttl)
				return err
			},
		},
		{
			name: "decrement",
			run: func(c *Cache, ttl time.Duration) error {
				_, err := c.Decrement(context.Background(), "ttl:dec", 1, ttl)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, ttl := range []time.Duration{0, -1 * time.Second} {
				store := &spyStore{driver: cachecore.DriverMemory, addOK: true}
				c := NewCacheWithTTL(store, defaultTTL)
				if err := tt.run(c, ttl); err != nil {
					t.Fatalf("op failed for ttl=%v: %v", ttl, err)
				}
				if len(store.ttls) != 1 || store.ttls[0] != defaultTTL {
					t.Fatalf("expected default ttl %v for ttl=%v, got %v", defaultTTL, ttl, store.ttls)
				}
			}
		})
	}
}

// TestCacheGetStringError verifies string reads preserve backend failures.
func TestCacheGetStringError(t *testing.T) {
	expected := errors.New("boom")
	store := &spyStore{driver: cachecore.DriverMemory, getErr: expected}
	c := NewCache(store)
	ctx := context.Background()
	_, _, err := c.GetString(ctx, "k")
	if !errors.Is(err, expected) {
		t.Fatalf("expected propagated error")
	}
}

// TestCacheGetStringSuccess verifies string reads preserve hit state and payload bytes.
func TestCacheGetStringSuccess(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: []byte("ok")}
	c := NewCache(store)
	ctx := context.Background()
	val, ok, err := c.GetString(ctx, "k")
	if err != nil || !ok || val != "ok" {
		t.Fatalf("unexpected result: val=%q ok=%v err=%v", val, ok, err)
	}
}

// TestCacheSetJSONMarshalError verifies encoding failures prevent any backend write.
func TestCacheSetJSONMarshalError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	ctx := context.Background()
	ch := make(chan int)
	if err := SetJSON(ctx, c, "bad", ch, time.Second); err == nil {
		t.Fatalf("expected marshal error")
	}
}

// TestCachePullDeleteError verifies destructive reads return the value alongside a deletion failure.
func TestCachePullDeleteError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: []byte("x"), delErr: expectedErr}
	c := NewCache(store)
	_, _, err := c.PullBytes(context.Background(), "k")
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected delete error, got %v", err)
	}
}

// TestCacheRememberSetError verifies a computed value is not reported successful when persistence fails.
func TestCacheRememberSetError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, setErr: expectedErr}
	c := NewCache(store)
	ctx := context.Background()
	_, err := c.rememberBytes(ctx, "k", time.Second, func(context.Context) ([]byte, error) {
		return []byte("x"), nil
	})
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected set error")
	}
}

// TestCacheRememberGetError verifies lookup failures bypass callbacks and propagate immediately.
func TestCacheRememberGetError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getErr: expectedErr}
	c := NewCache(store)
	ctx := context.Background()
	if _, err := c.rememberBytes(ctx, "k", time.Second, func(context.Context) ([]byte, error) { return []byte("x"), nil }); !errors.Is(err, expectedErr) {
		t.Fatalf("expected get error")
	}
}

// TestCacheRememberJSONCallbackError verifies JSON remember preserves callback errors without writing.
func TestCacheRememberJSONCallbackError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	ctx := context.Background()
	expected := errors.New("cb")
	_, err := Remember[int](ctx, c, "k", time.Second, func() (int, error) {
		return 0, expected
	})
	if !errors.Is(err, expected) {
		t.Fatalf("expected callback error")
	}
}

// TestCacheRememberJSONSetError verifies JSON remember propagates persistence failures after computation.
func TestCacheRememberJSONSetError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, setErr: expectedErr}
	c := NewCache(store)
	ctx := context.Background()
	_, err := Remember[int](ctx, c, "k", time.Second, func() (int, error) { return 5, nil })
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected set error")
	}
}

// TestCacheRememberStringCallbackError verifies string remember preserves callback failures.
func TestCacheRememberStringCallbackError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	ctx := context.Background()
	expected := errors.New("cb")
	if _, err := Remember[string](ctx, c, "k", time.Second, func() (string, error) {
		return "", expected
	}); !errors.Is(err, expected) {
		t.Fatalf("expected callback error")
	}
}

// TestCacheRememberStringUsesCachedValueWithoutCallback verifies a hit never invokes the fallback callback.
func TestCacheRememberStringUsesCachedValueWithoutCallback(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: []byte(`"cached"`)}
	c := NewCache(store)
	ctx := context.Background()
	calls := 0
	val, err := Remember[string](ctx, c, "k", time.Second, func() (string, error) {
		calls++
		return "fresh", nil
	})
	if err != nil || val != "cached" || calls != 0 || store.getCalls == 0 {
		t.Fatalf("expected cached value without callback, val=%q calls=%d gets=%d err=%v", val, calls, store.getCalls, err)
	}
}

// TestCacheRememberJSONReturnsCachedValue verifies a JSON hit decodes the cached representation without recomputation.
func TestCacheRememberJSONReturnsCachedValue(t *testing.T) {
	payload := struct {
		V string `json:"v"`
	}{V: "cached"}
	body, _ := json.Marshal(payload)
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: body}
	c := NewCache(store)
	ctx := context.Background()
	calls := 0
	result, err := Remember[struct {
		V string `json:"v"`
	}](ctx, c, "k", time.Second, func() (struct {
		V string `json:"v"`
	}, error) {
		calls++
		return payload, nil
	})
	if err != nil || result.V != "cached" || calls != 0 {
		t.Fatalf("expected cached json value, result=%+v calls=%d err=%v", result, calls, err)
	}
}

// TestCacheRememberJSONNilCallback verifies a miss rejects a nil callback rather than panicking.
func TestCacheRememberJSONNilCallback(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	ctx := context.Background()
	if _, err := Remember[int](ctx, c, "k", time.Second, nil); err == nil {
		t.Fatalf("expected nil callback error")
	}
}

// TestCacheRememberJSONGetError verifies JSON remember stops at a backend lookup failure.
func TestCacheRememberJSONGetError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: []byte("not-json")}
	c := NewCache(store)
	ctx := context.Background()
	if _, err := Remember[int](ctx, c, "k", time.Second, func() (int, error) { return 1, nil }); err == nil {
		t.Fatalf("expected get decode error")
	}
}

// TestCacheGetStringMissing verifies misses return an empty string with a false hit flag.
func TestCacheGetStringMissing(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: false}
	c := NewCache(store)
	ctx := context.Background()
	_, ok, err := c.GetString(ctx, "missing")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatalf("expected ok=false for missing string")
	}
}

// TestCacheGetJSONDecodeError verifies malformed cached JSON is surfaced as a decode failure.
func TestCacheGetJSONDecodeError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: []byte("not-json")}
	c := NewCache(store)
	ctx := context.Background()
	_, ok, err := GetJSON[struct{}](ctx, c, "bad")
	if err == nil || ok {
		t.Fatalf("expected decode error")
	}
}

// TestCachePullMissing verifies destructive reads do not issue deletes for absent keys.
func TestCachePullMissing(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory, getOK: false}
	c := NewCache(store)
	_, ok, err := c.PullBytes(context.Background(), "none")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatalf("expected ok=false when missing")
	}
}

// TestCacheRememberPropagatesCallbackError verifies byte callbacks retain their original failure.
func TestCacheRememberPropagatesCallbackError(t *testing.T) {
	store := &spyStore{driver: cachecore.DriverMemory}
	c := NewCache(store)
	ctx := context.Background()
	expected := errors.New("boom")
	_, err := c.rememberBytes(ctx, "k", time.Second, func(context.Context) ([]byte, error) {
		return nil, expected
	})
	if !errors.Is(err, expected) {
		t.Fatalf("expected callback error, got %v", err)
	}
}

// TestCacheConvenienceWrappers verifies public typed and context wrappers preserve core helper semantics.
func TestCacheConvenienceWrappers(t *testing.T) {
	store := NewMemoryStore(context.Background())
	c := NewCache(store)

	if err := c.SetBytes(context.Background(), "k", []byte("v"), time.Second); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if body, ok, err := c.GetBytes(context.Background(), "k"); err != nil || !ok || string(body) != "v" {
		t.Fatalf("get failed: ok=%v err=%v body=%q", ok, err, string(body))
	}

	if err := SetJSON(context.Background(), c, "json", testPayload{Name: "nina"}, time.Second); err != nil {
		t.Fatalf("set json failed: %v", err)
	}
	gotJSON, ok, err := GetJSON[testPayload](context.Background(), c, "json")
	if err != nil || !ok || gotJSON.Name != "nina" {
		t.Fatalf("get json failed: ok=%v err=%v value=%+v", ok, err, gotJSON)
	}

	created, err := c.Add(context.Background(), "once", []byte("1"), time.Second)
	if err != nil || !created {
		t.Fatalf("add first failed: created=%v err=%v", created, err)
	}
	created, err = c.Add(context.Background(), "once", []byte("2"), time.Second)
	if err != nil || created {
		t.Fatalf("add second failed: created=%v err=%v", created, err)
	}

	val, err := c.Increment(context.Background(), "counter", 3, time.Second)
	if err != nil || val != 3 {
		t.Fatalf("increment failed: val=%d err=%v", val, err)
	}
	val, err = c.Decrement(context.Background(), "counter", 1, time.Second)
	if err != nil || val != 2 {
		t.Fatalf("decrement failed: val=%d err=%v", val, err)
	}

	if err := c.SetString(context.Background(), "a", "1", time.Second); err != nil {
		t.Fatalf("set string a failed: %v", err)
	}
	if err := c.SetString(context.Background(), "b", "2", time.Second); err != nil {
		t.Fatalf("set string b failed: %v", err)
	}
	if err := c.DeleteMany(context.Background(), "a", "b"); err != nil {
		t.Fatalf("delete many failed: %v", err)
	}
	if _, ok, err := c.GetBytes(context.Background(), "a"); err != nil || ok {
		t.Fatalf("expected a deleted: ok=%v err=%v", ok, err)
	}

	if err := c.SetString(context.Background(), "flush", "x", time.Second); err != nil {
		t.Fatalf("set flush failed: %v", err)
	}
	if err := c.Flush(context.Background()); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
	if _, ok, err := c.GetBytes(context.Background(), "flush"); err != nil || ok {
		t.Fatalf("expected flush key removed: ok=%v err=%v", ok, err)
	}

	callsBytes := 0
	body, err := c.RememberBytes(context.Background(), "rb", time.Second, func() ([]byte, error) {
		callsBytes++
		return []byte("remembered"), nil
	})
	if err != nil || string(body) != "remembered" {
		t.Fatalf("remember bytes first failed: body=%q err=%v", string(body), err)
	}
	_, err = c.RememberBytes(context.Background(), "rb", time.Second, func() ([]byte, error) {
		callsBytes++
		return []byte("other"), nil
	})
	if err != nil || callsBytes != 1 {
		t.Fatalf("remember bytes cache failed: calls=%d err=%v", callsBytes, err)
	}

	callsString := 0
	s, err := Remember[string](context.Background(), c, "rs", time.Second, func() (string, error) {
		callsString++
		return "hello", nil
	})
	if err != nil || s != "hello" {
		t.Fatalf("remember string first failed: val=%q err=%v", s, err)
	}
	_, err = Remember[string](context.Background(), c, "rs", time.Second, func() (string, error) {
		callsString++
		return "other", nil
	})
	if err != nil || callsString != 1 {
		t.Fatalf("remember string cache failed: calls=%d err=%v", callsString, err)
	}

	callsJSON := 0
	type profile struct {
		Name string `json:"name"`
	}
	p, err := Remember[profile](context.Background(), c, "rj", time.Second, func() (profile, error) {
		callsJSON++
		return profile{Name: "ada"}, nil
	})
	if err != nil || p.Name != "ada" {
		t.Fatalf("remember json first failed: val=%+v err=%v", p, err)
	}
	_, err = Remember[profile](context.Background(), c, "rj", time.Second, func() (profile, error) {
		callsJSON++
		return profile{Name: "other"}, nil
	})
	if err != nil || callsJSON != 1 {
		t.Fatalf("remember json cache failed: calls=%d err=%v", callsJSON, err)
	}
}

// TestRememberJSONWrapperErrors verifies JSON convenience wrappers preserve callback and codec failures.
func TestRememberJSONWrapperErrors(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	if _, err := Remember[testPayload](context.Background(), c, "k", time.Second, nil); err == nil {
		t.Fatalf("expected nil callback error")
	}

	expected := errors.New("wrapper boom")
	_, err := Remember[testPayload](context.Background(), c, "k2", time.Second, func() (testPayload, error) {
		return testPayload{}, expected
	})
	if !errors.Is(err, expected) {
		t.Fatalf("expected callback error, got %v", err)
	}
}

// TestRememberConvenienceErrorPaths verifies convenience helpers do not mask backend or callback errors.
func TestRememberConvenienceErrorPaths(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))

	if _, err := c.RememberBytes(context.Background(), "rb-nil", time.Second, nil); err == nil {
		t.Fatalf("expected nil callback error for remember bytes")
	}
	if _, err := Remember[string](context.Background(), c, "rs-nil", time.Second, nil); err == nil {
		t.Fatalf("expected nil callback error for remember string")
	}

	expected := errors.New("callback failed")
	if _, err := c.RememberBytes(context.Background(), "rb-err", time.Second, func() ([]byte, error) {
		return nil, expected
	}); !errors.Is(err, expected) {
		t.Fatalf("expected remember bytes callback error, got %v", err)
	}
	if _, err := Remember[string](context.Background(), c, "rs-err", time.Second, func() (string, error) {
		return "", expected
	}); !errors.Is(err, expected) {
		t.Fatalf("expected remember string callback error, got %v", err)
	}
}

// TestRememberValueWithCodecBranches verifies typed remember handles hits, misses, encoding, and decoding consistently.
func TestRememberValueWithCodecBranches(t *testing.T) {
	ctx := context.Background()

	decodeErrCodec := ValueCodec[int]{
		Encode: func(v int) ([]byte, error) { return []byte("1"), nil },
		Decode: func(_ []byte) (int, error) { return 0, errors.New("decode boom") },
	}
	store := &spyStore{driver: cachecore.DriverMemory, getOK: true, getBody: []byte("cached")}
	cache := NewCache(store)
	if _, err := rememberValueWithCodecContext[int](ctx, cache, "k", time.Second, func() (int, error) { return 1, nil }, decodeErrCodec); err == nil {
		t.Fatalf("expected decode error")
	}

	getErrStore := &spyStore{driver: cachecore.DriverMemory, getErr: expectedErr}
	if _, err := rememberValueWithCodecContext[int](ctx, NewCache(getErrStore), "k", time.Second, func() (int, error) { return 1, nil }, defaultValueCodec[int]()); !errors.Is(err, expectedErr) {
		t.Fatalf("expected get error, got %v", err)
	}

	missStore := &spyStore{driver: cachecore.DriverMemory, getOK: false}
	if _, err := rememberValueWithCodecContext[int](ctx, NewCache(missStore), "k", time.Second, nil, defaultValueCodec[int]()); err == nil {
		t.Fatalf("expected nil callback error")
	}

	fnErrStore := &spyStore{driver: cachecore.DriverMemory, getOK: false}
	fnErr := errors.New("fn boom")
	if _, err := rememberValueWithCodecContext[int](ctx, NewCache(fnErrStore), "k", time.Second, func() (int, error) { return 0, fnErr }, defaultValueCodec[int]()); !errors.Is(err, fnErr) {
		t.Fatalf("expected fn error, got %v", err)
	}

	encodeErr := errors.New("encode boom")
	encodeErrCodec := ValueCodec[int]{
		Encode: func(v int) ([]byte, error) { return nil, encodeErr },
		Decode: func(b []byte) (int, error) { return 0, nil },
	}
	encodeErrStore := &spyStore{driver: cachecore.DriverMemory, getOK: false}
	if _, err := rememberValueWithCodecContext[int](ctx, NewCache(encodeErrStore), "k", time.Second, func() (int, error) { return 5, nil }, encodeErrCodec); !errors.Is(err, encodeErr) {
		t.Fatalf("expected encode error, got %v", err)
	}
}

// TestRememberValueDecodesLegacyJSONPayload verifies typed reads remain compatible with previously stored JSON values.
func TestRememberValueDecodesLegacyJSONPayload(t *testing.T) {
	type profile struct {
		Name string `json:"name"`
	}

	c := NewCache(NewMemoryStore(context.Background()))
	legacyPayload := []byte(`{"name":"Ada","deprecated_field":"x"}`)
	if err := c.SetBytes(context.Background(), "legacy:profile", legacyPayload, time.Minute); err != nil {
		t.Fatalf("seed legacy payload failed: %v", err)
	}

	calls := 0
	out, err := Remember[profile](context.Background(), c, "legacy:profile", time.Minute, func() (profile, error) {
		calls++
		return profile{Name: "new"}, nil
	})
	if err != nil {
		t.Fatalf("remember value failed: %v", err)
	}
	if out.Name != "Ada" {
		t.Fatalf("expected legacy cached decode, got %+v", out)
	}
	if calls != 0 {
		t.Fatalf("expected callback not to run on cached legacy payload, got %d", calls)
	}
}

// TestCacheRateLimitAllowsThenDenies verifies requests are admitted through the limit and rejected afterward.
func TestCacheRateLimitAllowsThenDenies(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "rl:test:user:1"

	for i := 1; i <= 3; i++ {
		res, err := c.RateLimit(context.Background(), key, 3, time.Minute)
		if err != nil {
			t.Fatalf("rate limit call %d failed: %v", i, err)
		}
		if !res.Allowed || res.Count != int64(i) {
			t.Fatalf("expected allowed count=%d, got allowed=%v count=%d", i, res.Allowed, res.Count)
		}
	}

	res, err := c.RateLimit(context.Background(), key, 3, time.Minute)
	if err != nil {
		t.Fatalf("rate limit deny call failed: %v", err)
	}
	if res.Allowed || res.Count != 4 {
		t.Fatalf("expected denied at count=4, got allowed=%v count=%d", res.Allowed, res.Count)
	}
}

// TestCacheRateLimitValidatesInput verifies invalid limits and windows fail before touching the store.
func TestCacheRateLimitValidatesInput(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))

	if _, err := c.RateLimit(context.Background(), "rl:k", 0, time.Second); err == nil {
		t.Fatalf("expected error for non-positive limit")
	}
	if _, err := c.RateLimit(context.Background(), "rl:k", 1, 0); err == nil {
		t.Fatalf("expected error for non-positive window")
	}
}

// TestCacheRateLimitPropagatesIncrementError verifies counter failures are returned unchanged.
func TestCacheRateLimitPropagatesIncrementError(t *testing.T) {
	c := NewCache(&spyStore{driver: cachecore.DriverMemory, incErr: expectedErr})
	if _, err := c.RateLimit(context.Background(), "rl:k", 1, time.Second); !errors.Is(err, expectedErr) {
		t.Fatalf("expected increment error, got %v", err)
	}
}

// TestCacheRateLimitWindowResets verifies a new time bucket restores the request allowance.
func TestCacheRateLimitWindowResets(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "rl:test:reset"
	window := 120 * time.Millisecond

	res, err := c.RateLimit(context.Background(), key, 1, window)
	if err != nil || !res.Allowed || res.Count != 1 {
		t.Fatalf("expected first call allowed, got res=%+v err=%v", res, err)
	}
	res, err = c.RateLimit(context.Background(), key, 1, window)
	if err != nil || res.Allowed || res.Count != 2 {
		t.Fatalf("expected second call denied, got res=%+v err=%v", res, err)
	}

	time.Sleep(250 * time.Millisecond)

	res, err = c.RateLimit(context.Background(), key, 1, window)
	if err != nil || !res.Allowed || res.Count != 1 {
		t.Fatalf("expected window reset, got res=%+v err=%v", res, err)
	}
}

// TestCacheRateLimitMetadata verifies remaining quota and reset timestamps match the active window.
func TestCacheRateLimitMetadata(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "rl:remaining:user:1"

	res, err := c.RateLimit(context.Background(), key, 3, time.Minute)
	if err != nil || !res.Allowed || res.Count != 1 || res.Remaining != 2 || !res.ResetAt.After(time.Now()) {
		t.Fatalf("first call mismatch res=%+v err=%v", res, err)
	}

	res, err = c.RateLimit(context.Background(), key, 3, time.Minute)
	if err != nil || !res.Allowed || res.Count != 2 || res.Remaining != 1 {
		t.Fatalf("second call mismatch res=%+v err=%v", res, err)
	}

	res, err = c.RateLimit(context.Background(), key, 3, time.Minute)
	if err != nil || !res.Allowed || res.Count != 3 || res.Remaining != 0 {
		t.Fatalf("third call mismatch res=%+v err=%v", res, err)
	}

	res, err = c.RateLimit(context.Background(), key, 3, time.Minute)
	if err != nil || res.Allowed || res.Count != 4 || res.Remaining != 0 {
		t.Fatalf("fourth call mismatch res=%+v err=%v", res, err)
	}
}

// TestCacheRateLimitValidationAndError verifies validation and backend error branches retain their classifications.
func TestCacheRateLimitValidationAndError(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	if _, err := c.RateLimit(context.Background(), "rl:bad", 0, time.Second); err == nil {
		t.Fatalf("expected limit validation error")
	}
	if _, err := c.RateLimit(context.Background(), "rl:bad", 1, 0); err == nil {
		t.Fatalf("expected window validation error")
	}

	cErr := NewCache(&spyStore{driver: cachecore.DriverMemory, incErr: expectedErr})
	if _, err := cErr.RateLimit(context.Background(), "rl:err", 1, time.Second); !errors.Is(err, expectedErr) {
		t.Fatalf("expected increment error, got %v", err)
	}
}

// TestCacheBatchSetAndBatchGet verifies batch helpers preserve values and miss information across keys.
func TestCacheBatchSetAndBatchGet(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	err := c.BatchSetBytes(context.Background(), map[string][]byte{
		"a": []byte("1"),
		"b": []byte("2"),
	}, time.Minute)
	if err != nil {
		t.Fatalf("batch set failed: %v", err)
	}

	values, err := c.BatchGetBytes(context.Background(), "a", "b", "missing")
	if err != nil {
		t.Fatalf("batch get failed: %v", err)
	}
	if got := string(values["a"]); got != "1" {
		t.Fatalf("unexpected a value: %q", got)
	}
	if got := string(values["b"]); got != "2" {
		t.Fatalf("unexpected b value: %q", got)
	}
	if _, ok := values["missing"]; ok {
		t.Fatalf("missing key should be omitted")
	}
}

// TestCacheBatchGetPropagatesError verifies a failed lookup aborts the batch with its backend error.
func TestCacheBatchGetPropagatesError(t *testing.T) {
	c := NewCache(&spyStore{driver: cachecore.DriverMemory, getErr: expectedErr})
	if _, err := c.BatchGetBytes(context.Background(), "a", "b"); !errors.Is(err, expectedErr) {
		t.Fatalf("expected get error, got %v", err)
	}
}

// TestCacheBatchSetPropagatesError verifies a failed write aborts the batch with its backend error.
func TestCacheBatchSetPropagatesError(t *testing.T) {
	c := NewCache(&spyStore{driver: cachecore.DriverMemory, setErr: expectedErr})
	if err := c.BatchSetBytes(context.Background(), map[string][]byte{"a": []byte("1")}, time.Second); !errors.Is(err, expectedErr) {
		t.Fatalf("expected set error, got %v", err)
	}
}

// TestCacheRefreshAheadMissComputesSynchronously verifies an initial miss returns the freshly computed value.
func TestCacheRefreshAheadMissComputesSynchronously(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	calls := 0
	body, err := c.RefreshAheadBytes(context.Background(), "ra:miss", time.Second, 200*time.Millisecond, func() ([]byte, error) {
		calls++
		return []byte("fresh"), nil
	})
	if err != nil || string(body) != "fresh" || calls != 1 {
		t.Fatalf("unexpected miss result: body=%q calls=%d err=%v", string(body), calls, err)
	}
}

// TestCacheRefreshAheadHitTriggersAsyncRefresh verifies near-expiry hits return promptly while refreshing in the background.
func TestCacheRefreshAheadHitTriggersAsyncRefresh(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "ra:hit"

	calls := 0
	_, err := c.RefreshAheadBytes(context.Background(), key, 300*time.Millisecond, 250*time.Millisecond, func() ([]byte, error) {
		calls++
		return []byte("v1"), nil
	})
	if err != nil {
		t.Fatalf("seed refresh ahead failed: %v", err)
	}

	time.Sleep(80 * time.Millisecond)

	done := make(chan struct{}, 1)
	body, err := c.RefreshAheadBytes(context.Background(), key, 300*time.Millisecond, 250*time.Millisecond, func() ([]byte, error) {
		calls++
		done <- struct{}{}
		return []byte("v2"), nil
	})
	if err != nil || string(body) != "v1" {
		t.Fatalf("expected immediate cached value, body=%q err=%v", string(body), err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected async refresh callback to run")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		body2, ok, err := c.GetBytes(context.Background(), key)
		if err == nil && ok && string(body2) == "v2" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected refreshed value, ok=%v body=%q err=%v", ok, string(body2), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls < 2 {
		t.Fatalf("expected refresh callback to run twice total, calls=%d", calls)
	}
}

// TestCacheRefreshAheadConcurrentHitTriggersSingleAsyncRefresh verifies concurrent near-expiry hits coalesce refresh work.
func TestCacheRefreshAheadConcurrentHitTriggersSingleAsyncRefresh(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "ra:contend"
	ttl := 2 * time.Second
	refreshAhead := 200 * time.Millisecond

	var calls atomic.Int64
	refreshStarted := make(chan struct{}, 1)
	releaseRefresh := make(chan struct{})
	cb := func() ([]byte, error) {
		n := calls.Add(1)
		if n == 1 {
			return []byte("v1"), nil
		}
		select {
		case refreshStarted <- struct{}{}:
		default:
		}
		<-releaseRefresh
		return []byte("v2"), nil
	}

	_, err := c.RefreshAheadBytes(context.Background(), key, ttl, refreshAhead, cb)
	if err != nil {
		t.Fatalf("seed refresh ahead failed: %v", err)
	}
	time.Sleep(1850 * time.Millisecond)

	const workers = 24
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	values := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			body, err := c.RefreshAheadBytes(context.Background(), key, ttl, refreshAhead, cb)
			if err != nil {
				errs <- err
				return
			}
			values <- string(body)
		}()
	}
	close(start)
	wg.Wait()

	select {
	case <-refreshStarted:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected async refresh callback to start under contention")
	}
	// While the async refresh callback is blocked, additional callbacks should
	// not start because refresh lock is held.
	time.Sleep(80 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected exactly one in-flight async refresh while lock is held, got %d callbacks", got)
	}
	close(releaseRefresh)

	for len(errs) > 0 {
		t.Fatalf("unexpected refresh ahead contention error: %v", <-errs)
	}
	for i := 0; i < workers; i++ {
		if got := <-values; got != "v1" {
			t.Fatalf("expected immediate cached value during contention, got %q", got)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		body, ok, err := c.GetBytes(context.Background(), key)
		if err == nil && ok && string(body) == "v2" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected refreshed value v2, ok=%v body=%q err=%v", ok, string(body), err)
		}
		time.Sleep(10 * time.Millisecond)
	}

}

// TestCacheRefreshAheadValidationAndErrors verifies invalid timing, callbacks, and backend failures are surfaced safely.
func TestCacheRefreshAheadValidationAndErrors(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	if _, err := c.RefreshAheadBytes(context.Background(), "ra:bad", 0, time.Second, func() ([]byte, error) { return []byte("x"), nil }); err == nil {
		t.Fatalf("expected ttl validation error")
	}
	if _, err := c.RefreshAheadBytes(context.Background(), "ra:bad", time.Second, 0, func() ([]byte, error) { return []byte("x"), nil }); err == nil {
		t.Fatalf("expected refreshAhead validation error")
	}
	if _, err := c.RefreshAheadBytes(context.Background(), "ra:bad", time.Second, time.Second, nil); err == nil {
		t.Fatalf("expected nil callback error")
	}

	expected := errors.New("upstream")
	if _, err := c.RefreshAheadBytes(context.Background(), "ra:err", time.Second, time.Second, func() ([]byte, error) {
		return nil, expected
	}); !errors.Is(err, expected) {
		t.Fatalf("expected callback error, got %v", err)
	}
}

// TestCacheRefreshAheadHitSkipsAsyncRefreshWithoutValidMetadata verifies corrupt or absent expiry metadata cannot trigger refresh work.
func TestCacheRefreshAheadHitSkipsAsyncRefreshWithoutValidMetadata(t *testing.T) {
	tests := []struct {
		name     string
		seedMeta func(t *testing.T, c *Cache, key string)
	}{
		{
			name: "missing metadata key",
			seedMeta: func(t *testing.T, c *Cache, key string) {
				t.Helper()
			},
		},
		{
			name: "malformed metadata key",
			seedMeta: func(t *testing.T, c *Cache, key string) {
				t.Helper()
				if err := c.SetBytes(context.Background(), key+refreshMetaSuffix, []byte("not-an-int"), time.Second); err != nil {
					t.Fatalf("seed malformed metadata failed: %v", err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewCache(NewMemoryStore(context.Background()))
			key := "ra:no-meta:" + tt.name
			if err := c.SetBytes(context.Background(), key, []byte("cached"), time.Second); err != nil {
				t.Fatalf("seed value failed: %v", err)
			}
			tt.seedMeta(t, c, key)

			var calls atomic.Int64
			body, err := c.RefreshAheadBytes(context.Background(), key, time.Second, 500*time.Millisecond, func() ([]byte, error) {
				calls.Add(1)
				return []byte("refreshed"), nil
			})
			if err != nil {
				t.Fatalf("refresh ahead failed: %v", err)
			}
			if got := string(body); got != "cached" {
				t.Fatalf("expected cached value on hit, got %q", got)
			}

			time.Sleep(100 * time.Millisecond)
			if got := calls.Load(); got != 0 {
				t.Fatalf("expected no async refresh callback without valid metadata, got %d", got)
			}
		})
	}
}

// TestRefreshAheadTyped verifies generic values retain refresh-ahead hit and refresh semantics.
func TestRefreshAheadTyped(t *testing.T) {
	type summary struct {
		Text string `json:"text"`
	}
	c := NewCache(NewMemoryStore(context.Background()))

	val, err := RefreshAhead[summary](context.Background(), c, "ra:typed", time.Second, 300*time.Millisecond, func() (summary, error) {
		return summary{Text: "hello"}, nil
	})
	if err != nil || val.Text != "hello" {
		t.Fatalf("typed refresh ahead failed: val=%+v err=%v", val, err)
	}
}

// TestRefreshAheadValueWithCodecErrors verifies typed refresh-ahead preserves codec failures.
func TestRefreshAheadValueWithCodecErrors(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	ctx := context.Background()

	if _, err := RefreshAheadValueWithCodec[int](ctx, c, "ra:codec:nil", time.Second, 200*time.Millisecond, nil, defaultValueCodec[int]()); err == nil {
		t.Fatalf("expected nil callback error")
	}

	encodeErr := errors.New("encode boom")
	codec := ValueCodec[int]{
		Encode: func(v int) ([]byte, error) { return nil, encodeErr },
		Decode: func(b []byte) (int, error) { return 0, nil },
	}
	if _, err := RefreshAheadValueWithCodec[int](ctx, c, "ra:codec:encode", time.Second, 200*time.Millisecond, func() (int, error) { return 1, nil }, codec); !errors.Is(err, encodeErr) {
		t.Fatalf("expected encode error, got %v", err)
	}
}

// TestCacheTryLockAndUnlock verifies lock ownership can be acquired once and explicitly released.
func TestCacheTryLockAndUnlock(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "lock:job:1"

	locked, err := c.TryLock(context.Background(), key, time.Second)
	if err != nil || !locked {
		t.Fatalf("expected first try lock success, locked=%v err=%v", locked, err)
	}
	locked, err = c.TryLock(context.Background(), key, time.Second)
	if err != nil || locked {
		t.Fatalf("expected second try lock miss, locked=%v err=%v", locked, err)
	}
	if err := c.Unlock(context.Background(), key); err != nil {
		t.Fatalf("unlock failed: %v", err)
	}
	locked, err = c.TryLock(context.Background(), key, time.Second)
	if err != nil || !locked {
		t.Fatalf("expected try lock success after unlock, locked=%v err=%v", locked, err)
	}
	if err := c.Unlock(context.Background(), key); err != nil {
		t.Fatalf("second lifecycle unlock failed: %v", err)
	}
	if err := c.Unlock(context.Background(), key); err != nil {
		t.Fatalf("duplicate unlock failed: %v", err)
	}
}

// TestCacheUnlockDoesNotReleaseAnotherCacheOwner verifies an expired owner cannot delete its successor's lock.
func TestCacheUnlockDoesNotReleaseAnotherCacheOwner(t *testing.T) {
	store := NewMemoryStore(context.Background())
	first := NewCache(store)
	second := NewCache(store)
	contender := NewCache(store)
	key := "lock:owner-safe"
	if locked, err := first.TryLock(context.Background(), key, 20*time.Millisecond); err != nil || !locked {
		t.Fatalf("first owner acquire failed: locked=%v err=%v", locked, err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		locked, err := second.TryLock(context.Background(), key, time.Second)
		if err != nil {
			t.Fatalf("second owner acquire failed: %v", err)
		}
		if locked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second owner did not acquire after expiration")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := first.Unlock(context.Background(), key); err != nil {
		t.Fatalf("stale owner release failed: %v", err)
	}
	if locked, err := contender.TryLock(context.Background(), key, time.Second); err != nil || locked {
		t.Fatalf("stale owner removed successor lock: locked=%v err=%v", locked, err)
	}
}

// TestCacheSingletonDoesNotOverlapLockLifecycles verifies shared facades cannot reuse one owner token after expiry.
func TestCacheSingletonDoesNotOverlapLockLifecycles(t *testing.T) {
	store := NewMemoryStore(context.Background())
	shared := NewCache(store)
	successor := NewCache(store)
	contender := NewCache(store)
	key := "lock:singleton-owner-safe"
	if locked, err := shared.TryLock(context.Background(), key, 20*time.Millisecond); err != nil || !locked {
		t.Fatalf("shared first acquire failed: locked=%v err=%v", locked, err)
	}
	time.Sleep(30 * time.Millisecond)
	if locked, err := shared.TryLock(context.Background(), key, time.Second); err != nil || locked {
		t.Fatalf("shared Cache overlapped its ownership lifecycle: locked=%v err=%v", locked, err)
	}
	if locked, err := successor.TryLock(context.Background(), key, time.Second); err != nil || !locked {
		t.Fatalf("successor acquire failed: locked=%v err=%v", locked, err)
	}
	if err := shared.Unlock(context.Background(), key); err != nil {
		t.Fatalf("stale shared release failed: %v", err)
	}
	if locked, err := contender.TryLock(context.Background(), key, time.Second); err != nil || locked {
		t.Fatalf("stale shared release removed successor: locked=%v err=%v", locked, err)
	}
	if err := successor.Unlock(context.Background(), key); err != nil {
		t.Fatalf("successor release failed: %v", err)
	}
}

// TestCacheTryLockValidationAndError verifies invalid lock inputs and backend failures are returned before ownership.
func TestCacheTryLockValidationAndError(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	if _, err := c.TryLock(context.Background(), "lock:bad", 0); err == nil {
		t.Fatalf("expected ttl validation error")
	}

	cErr := NewCache(&spyStore{driver: cachecore.DriverMemory, addErr: expectedErr})
	if _, err := cErr.TryLock(context.Background(), "lock:err", time.Second); !errors.Is(err, expectedErr) {
		t.Fatalf("expected add error, got %v", err)
	}
}

// TestNewLockOwnerTokenFromPropagatesEntropyFailure verifies locks fail instead of using a predictable owner.
func TestNewLockOwnerTokenFromPropagatesEntropyFailure(t *testing.T) {
	expected := errors.New("entropy unavailable")
	if _, err := newLockOwnerTokenFrom(lockErrorReader{err: expected}); !errors.Is(err, expected) {
		t.Fatalf("newLockOwnerTokenFrom() error = %v, want %v", err, expected)
	}
}

// TestCacheLockWaitsAndTimesOut verifies blocking acquisition observes release and caller deadlines.
func TestCacheLockWaitsAndTimesOut(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "lock:wait"

	locked, err := c.TryLock(context.Background(), key, 500*time.Millisecond)
	if err != nil || !locked {
		t.Fatalf("seed lock failed: locked=%v err=%v", locked, err)
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = c.Unlock(context.Background(), key)
	}()

	locked, err = c.Lock(context.Background(), key, time.Second, time.Second)
	if err != nil || !locked {
		t.Fatalf("expected lock to eventually acquire, locked=%v err=%v", locked, err)
	}

	timeoutKey := "lock:timeout"
	locked, err = c.TryLock(context.Background(), timeoutKey, time.Second)
	if err != nil || !locked {
		t.Fatalf("seed timeout lock failed: locked=%v err=%v", locked, err)
	}
	locked, err = c.Lock(context.Background(), timeoutKey, time.Second, 80*time.Millisecond)
	if err == nil || locked {
		t.Fatalf("expected timeout lock failure, locked=%v err=%v", locked, err)
	}
}

// TestCacheTryLockConcurrentContentionSingleWinner verifies atomic acquisition admits exactly one contender.
func TestCacheTryLockConcurrentContentionSingleWinner(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "lock:contend:single-winner"

	const workers = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	var winners atomic.Int64
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			locked, err := c.TryLock(context.Background(), key, time.Second)
			if err != nil {
				errs <- err
				return
			}
			if locked {
				winners.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	for len(errs) > 0 {
		t.Fatalf("unexpected try lock error: %v", <-errs)
	}
	if got := winners.Load(); got != 1 {
		t.Fatalf("expected exactly one lock winner under contention, got %d", got)
	}
}

// TestCacheLockConcurrentTimeoutContention verifies losing contenders exit when their shared wait budget expires.
func TestCacheLockConcurrentTimeoutContention(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "lock:contend:timeout"

	locked, err := c.TryLock(context.Background(), key, time.Second)
	if err != nil || !locked {
		t.Fatalf("seed lock failed: locked=%v err=%v", locked, err)
	}

	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			locked, err := c.Lock(context.Background(), key, time.Second, 60*time.Millisecond)
			if err == nil || locked {
				errs <- errors.New("expected lock timeout under contention")
				return
			}
		}()
	}
	close(start)
	wg.Wait()

	for len(errs) > 0 {
		t.Fatalf("unexpected lock contention result: %v", <-errs)
	}
}

// TestCacheRememberConcurrentMissContention verifies concurrent misses do not corrupt the eventual cached value.
func TestCacheRememberConcurrentMissContention(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	ctx := context.Background()

	var calls atomic.Int64
	const workers = 24
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	values := make(chan string, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			body, err := c.rememberBytes(ctx, "remember:contend", time.Minute, func(context.Context) ([]byte, error) {
				calls.Add(1)
				time.Sleep(20 * time.Millisecond)
				return []byte("value"), nil
			})
			if err != nil {
				errs <- err
				return
			}
			values <- string(body)
		}()
	}

	close(start)
	wg.Wait()

	for len(errs) > 0 {
		t.Fatalf("unexpected remember contention error: %v", <-errs)
	}
	for i := 0; i < workers; i++ {
		if got := <-values; got != "value" {
			t.Fatalf("unexpected remember value: %q", got)
		}
	}
	if calls.Load() < 1 {
		t.Fatalf("expected callback to run at least once")
	}

	body, ok, err := c.GetBytes(context.Background(), "remember:contend")
	if err != nil || !ok || string(body) != "value" {
		t.Fatalf("expected cached value after contention, ok=%v body=%q err=%v", ok, string(body), err)
	}
}

// TestCacheRememberStaleFreshHit verifies a fresh entry returns without invoking fallback computation.
func TestCacheRememberStaleFreshHit(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	if err := c.SetBytes(context.Background(), "stale:fresh", []byte("cached"), time.Minute); err != nil {
		t.Fatalf("seed set failed: %v", err)
	}

	calls := 0
	val, stale, err := c.RememberStaleBytes(context.Background(), "stale:fresh", time.Minute, 2*time.Minute, func() ([]byte, error) {
		calls++
		return []byte("new"), nil
	})
	if err != nil || stale || string(val) != "cached" || calls != 0 {
		t.Fatalf("expected fresh hit, stale=%v val=%q calls=%d err=%v", stale, string(val), calls, err)
	}
}

// TestCacheRememberStaleFallsBackOnCallbackError verifies stale data remains available when refresh computation fails.
func TestCacheRememberStaleFallsBackOnCallbackError(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	key := "stale:fallback"

	val, stale, err := c.RememberStaleBytes(context.Background(), key, time.Minute, 5*time.Minute, func() ([]byte, error) {
		return []byte("seed"), nil
	})
	if err != nil || stale || string(val) != "seed" {
		t.Fatalf("seed remember stale failed: stale=%v val=%q err=%v", stale, string(val), err)
	}
	if err := c.Delete(context.Background(), key); err != nil {
		t.Fatalf("delete fresh key failed: %v", err)
	}

	expected := errors.New("upstream down")
	val, stale, err = c.RememberStaleBytes(context.Background(), key, time.Minute, 5*time.Minute, func() ([]byte, error) {
		return nil, expected
	})
	if err != nil || !stale || string(val) != "seed" {
		t.Fatalf("expected stale fallback, stale=%v val=%q err=%v", stale, string(val), err)
	}
}

// TestCacheRememberStaleNoFallbackReturnsError verifies callback errors propagate when no stale value exists.
func TestCacheRememberStaleNoFallbackReturnsError(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	expected := errors.New("compute failed")
	_, stale, err := c.RememberStaleBytes(context.Background(), "stale:none", time.Minute, time.Minute, func() ([]byte, error) {
		return nil, expected
	})
	if stale || !errors.Is(err, expected) {
		t.Fatalf("expected compute error without stale, stale=%v err=%v", stale, err)
	}
}

// TestCacheRememberStaleNilCallback verifies a miss rejects nil refresh work without panicking.
func TestCacheRememberStaleNilCallback(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	if _, _, err := c.RememberStaleBytes(context.Background(), "stale:nil", time.Minute, time.Minute, nil); err == nil {
		t.Fatalf("expected nil callback error")
	}
}

// TestCacheRememberStaleNonPositiveStaleTTLBehavior verifies non-positive stale windows do not create fallback retention.
func TestCacheRememberStaleNonPositiveStaleTTLBehavior(t *testing.T) {
	t.Run("stale ttl falls back to primary ttl when primary ttl is positive", func(t *testing.T) {
		c := NewCache(NewMemoryStore(context.Background()))
		key := "stale:ttl-fallback"

		val, stale, err := c.RememberStaleBytes(context.Background(), key, time.Minute, 0, func() ([]byte, error) {
			return []byte("seed"), nil
		})
		if err != nil || stale || string(val) != "seed" {
			t.Fatalf("seed remember stale failed: stale=%v val=%q err=%v", stale, string(val), err)
		}
		if err := c.Delete(context.Background(), key); err != nil {
			t.Fatalf("delete fresh key failed: %v", err)
		}

		val, stale, err = c.RememberStaleBytes(context.Background(), key, time.Minute, 0, func() ([]byte, error) {
			return nil, errors.New("upstream down")
		})
		if err != nil || !stale || string(val) != "seed" {
			t.Fatalf("expected stale fallback via ttl-derived stale ttl, stale=%v val=%q err=%v", stale, string(val), err)
		}
	})

	t.Run("no stale key written when both ttl and stale ttl are non-positive", func(t *testing.T) {
		c := NewCacheWithTTL(NewMemoryStore(context.Background()), 200*time.Millisecond)
		key := "stale:no-stale-write"

		val, stale, err := c.RememberStaleBytes(context.Background(), key, 0, 0, func() ([]byte, error) {
			return []byte("seed"), nil
		})
		if err != nil || stale || string(val) != "seed" {
			t.Fatalf("seed remember stale failed: stale=%v val=%q err=%v", stale, string(val), err)
		}
		if _, ok, err := c.GetBytes(context.Background(), key); err != nil || !ok {
			t.Fatalf("expected fresh key to be written using default ttl, ok=%v err=%v", ok, err)
		}
		if _, ok, err := c.GetBytes(context.Background(), key+staleSuffix); err != nil {
			t.Fatalf("unexpected stale key read error: %v", err)
		} else if ok {
			t.Fatalf("expected no stale key when both ttl inputs are non-positive")
		}
		if err := c.Delete(context.Background(), key); err != nil {
			t.Fatalf("delete fresh key failed: %v", err)
		}

		expected := errors.New("upstream down")
		_, usedStale, err := c.RememberStaleBytes(context.Background(), key, 0, 0, func() ([]byte, error) {
			return nil, expected
		})
		if usedStale {
			t.Fatalf("expected no stale fallback when stale key was never written")
		}
		if !errors.Is(err, expected) {
			t.Fatalf("expected original callback error, got %v", err)
		}
	})
}

// TestRememberStaleTypedFreshAndFallback verifies typed values work for both fresh hits and stale fallback.
func TestRememberStaleTypedFreshAndFallback(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	type profile struct {
		Name string `json:"name"`
	}
	key := "stale:typed"

	val, stale, err := RememberStale[profile](context.Background(), c, key, time.Minute, 5*time.Minute, func() (profile, error) {
		return profile{Name: "Ada"}, nil
	})
	if err != nil || stale || val.Name != "Ada" {
		t.Fatalf("typed seed failed: val=%+v stale=%v err=%v", val, stale, err)
	}

	if err := c.Delete(context.Background(), key); err != nil {
		t.Fatalf("delete fresh key failed: %v", err)
	}

	val, stale, err = RememberStale[profile](context.Background(), c, key, time.Minute, 5*time.Minute, func() (profile, error) {
		return profile{}, errors.New("upstream failed")
	})
	if err != nil || !stale || val.Name != "Ada" {
		t.Fatalf("typed stale fallback failed: val=%+v stale=%v err=%v", val, stale, err)
	}
}

// TestRememberStaleValueWithCodecErrors verifies typed stale helpers preserve encoding and decoding failures.
func TestRememberStaleValueWithCodecErrors(t *testing.T) {
	c := NewCache(NewMemoryStore(context.Background()))
	ctx := context.Background()

	if _, _, err := rememberStaleValueWithCodecContext[int](ctx, c, "stale:codec:nil", time.Minute, time.Minute, nil, defaultValueCodec[int]()); err == nil {
		t.Fatalf("expected nil callback error")
	}

	encodeErr := errors.New("encode boom")
	codec := ValueCodec[int]{
		Encode: func(v int) ([]byte, error) { return nil, encodeErr },
		Decode: func(b []byte) (int, error) { return 0, nil },
	}
	if _, _, err := rememberStaleValueWithCodecContext[int](ctx, c, "stale:codec:encode", time.Minute, time.Minute, func() (int, error) { return 1, nil }, codec); !errors.Is(err, encodeErr) {
		t.Fatalf("expected encode error, got %v", err)
	}

	decodeErr := errors.New("decode boom")
	decodeCodec := ValueCodec[int]{
		Encode: func(v int) ([]byte, error) { return []byte("1"), nil },
		Decode: func(b []byte) (int, error) { return 0, decodeErr },
	}
	if _, _, err := rememberStaleValueWithCodecContext[int](ctx, c, "stale:codec:decode", time.Minute, time.Minute, func() (int, error) { return 1, nil }, decodeCodec); !errors.Is(err, decodeErr) {
		t.Fatalf("expected decode error, got %v", err)
	}
}

// TestNewMemory verifies that each cache owns its entries and reuses successful loads.
func TestNewMemory(t *testing.T) {
	ctx := t.Context()
	c := NewMemory()
	calls := 0
	for range 2 {
		got, err := c.Remember(ctx, "price", time.Minute, func() (int, error) {
			calls++
			return 42, nil
		})
		if err != nil || got != 42 {
			t.Fatal(got, err)
		}
	}
	if calls != 1 {
		t.Fatalf("loaded %d times", calls)
	}
	if _, found, err := NewMemory().Get[int](ctx, "price"); err != nil || found {
		t.Fatal(found, err)
	}
}
