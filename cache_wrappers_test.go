package cache

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/goforj/cache/cachecore"
)

// TestGenericMethodSurface verifies every Go 1.27 method form preserves the typed helper behavior.
func TestGenericMethodSurface(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := NewCache(NewMemoryStore(ctx))

	type payload struct {
		Name string `json:"name"`
	}

	// Method expressions and values are important for dependency injection and callback composition.
	set := (*Cache).Set[payload]
	get := c.Get[payload]
	_ = (*Cache).SetJSON[payload]
	_ = (*Cache).GetJSON[payload]
	_ = (*Cache).RefreshAhead[payload]
	_ = (*Cache).RefreshAheadValueWithCodec[int]
	_ = (*Cache).Pull[payload]
	_ = (*Cache).Remember[payload]
	_ = (*Cache).RememberStale[payload]

	if err := set(c, ctx, "method:get", payload{Name: "Ada"}, time.Minute); err != nil {
		t.Fatalf("Set method expression failed: %v", err)
	}
	got, ok, err := get(ctx, "method:get")
	if err != nil || !ok || got.Name != "Ada" {
		t.Fatalf("Get method value failed: ok=%v got=%+v err=%v", ok, got, err)
	}

	if err := c.SetJSON(context.Background(), "method:json", payload{Name: "Grace"}, time.Minute); err != nil {
		t.Fatalf("SetJSON method failed: %v", err)
	}
	got, ok, err = c.GetJSON[payload](context.Background(), "method:json")
	if err != nil || !ok || got.Name != "Grace" {
		t.Fatalf("GetJSON method failed: ok=%v got=%+v err=%v", ok, got, err)
	}

	if err := c.Set(context.Background(), "method:pull", payload{Name: "Linus"}, time.Minute); err != nil {
		t.Fatalf("seed Pull method: %v", err)
	}
	got, ok, err = c.Pull[payload](context.Background(), "method:pull")
	if err != nil || !ok || got.Name != "Linus" {
		t.Fatalf("Pull method failed: ok=%v got=%+v err=%v", ok, got, err)
	}

	remembered, err := c.Remember(context.Background(), "method:remember", time.Minute, func() (payload, error) {
		return payload{Name: "Margaret"}, nil
	})
	if err != nil || remembered.Name != "Margaret" {
		t.Fatalf("Remember method failed: got=%+v err=%v", remembered, err)
	}

	stale, usedStale, err := c.RememberStale(context.Background(), "method:stale", time.Minute, 2*time.Minute, func() (payload, error) {
		return payload{Name: "Barbara"}, nil
	})
	if err != nil || usedStale || stale.Name != "Barbara" {
		t.Fatalf("RememberStale method failed: stale=%v got=%+v err=%v", usedStale, stale, err)
	}

	refreshed, err := c.RefreshAhead(context.Background(), "method:refresh", time.Minute, 10*time.Second, func() (payload, error) {
		return payload{Name: "Edsger"}, nil
	})
	if err != nil || refreshed.Name != "Edsger" {
		t.Fatalf("RefreshAhead method failed: got=%+v err=%v", refreshed, err)
	}

	codec := ValueCodec[int]{
		Encode: func(value int) ([]byte, error) { return []byte(strconv.Itoa(value)), nil },
		Decode: func(body []byte) (int, error) { return strconv.Atoi(string(body)) },
	}
	custom, err := c.RefreshAheadValueWithCodec(context.Background(), "method:codec", time.Minute, 10*time.Second, func() (int, error) {
		return 27, nil
	}, codec)
	if err != nil || custom != 27 {
		t.Fatalf("RefreshAheadValueWithCodec method failed: got=%d err=%v", custom, err)
	}
}

// TestGenericMethodNilCallbacks verifies receiver methods reject missing cache loaders without panicking.
func TestGenericMethodNilCallbacks(t *testing.T) {
	t.Parallel()
	c := NewCache(NewMemoryStore(context.Background()))

	if _, err := c.RefreshAhead[int](context.Background(), "method:nil:refresh", time.Minute, time.Second, nil); err == nil {
		t.Fatal("expected RefreshAhead to reject a nil callback")
	}
	if _, err := c.Remember[int](context.Background(), "method:nil:remember", time.Minute, nil); err == nil {
		t.Fatal("expected Remember to reject a nil callback")
	}
	if _, _, err := c.RememberStale[int](context.Background(), "method:nil:stale", time.Minute, 2*time.Minute, nil); err == nil {
		t.Fatal("expected RememberStale to reject a nil callback")
	}
}

// TestGenericMethodsDeliverOperationContext verifies typed methods forward the context supplied to each operation.
func TestGenericMethodsDeliverOperationContext(t *testing.T) {
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "bound")
	var observed []context.Context
	c := NewCache(NewMemoryStore(context.Background())).WithObserver(ObserverFunc(func(got context.Context, _ CacheOpEvent) {
		observed = append(observed, got)
	}))

	if err := c.Set(ctx, "context:key", "value", time.Minute); err != nil {
		t.Fatalf("Set with operation context failed: %v", err)
	}
	if len(observed) == 0 {
		t.Fatal("expected observer calls")
	}
	for _, got := range observed {
		if got.Value(contextKey{}) != "bound" {
			t.Fatalf("observer received unexpected context: %v", got)
		}
	}

	observed = nil
	codec := ValueCodec[int]{
		Encode: func(value int) ([]byte, error) { return []byte(strconv.Itoa(value)), nil },
		Decode: func(body []byte) (int, error) { return strconv.Atoi(string(body)) },
	}
	if _, err := RefreshAheadValueWithCodec(nil, c, "context:nil", time.Minute, time.Second, func() (int, error) {
		return 1, nil
	}, codec); err != nil {
		t.Fatalf("compatibility function with nil context failed: %v", err)
	}
	for _, got := range observed {
		if got == nil {
			t.Fatal("observer received a nil normalized context")
		}
	}
}

// TestGenericTypedWrappers verifies typed cache helpers encode and decode values consistently.
func TestGenericTypedWrappers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := NewCache(NewMemoryStore(ctx))

	type payload struct {
		Name string `json:"name"`
	}

	if err := Set(context.Background(), c, "typed:set", payload{Name: "Ada"}, time.Second); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := Set(ctx, c, "typed:setctx", payload{Name: "Grace"}, time.Second); err != nil {
		t.Fatalf("Set with operation context failed: %v", err)
	}

	got, ok, err := Get[payload](context.Background(), c, "typed:set")
	if err != nil || !ok || got.Name != "Ada" {
		t.Fatalf("Get failed: ok=%v got=%+v err=%v", ok, got, err)
	}
	got, ok, err = Get[payload](ctx, c, "typed:setctx")
	if err != nil || !ok || got.Name != "Grace" {
		t.Fatalf("Get with operation context failed: ok=%v got=%+v err=%v", ok, got, err)
	}

	if err := Set(context.Background(), c, "typed:pull", payload{Name: "Linus"}, time.Second); err != nil {
		t.Fatalf("seed pull failed: %v", err)
	}
	pulled, ok, err := Pull[payload](context.Background(), c, "typed:pull")
	if err != nil || !ok || pulled.Name != "Linus" {
		t.Fatalf("Pull failed: ok=%v got=%+v err=%v", ok, pulled, err)
	}
	pulled, ok, err = Pull[payload](ctx, c, "typed:pull")
	if err != nil || ok {
		t.Fatalf("Pull with operation context miss expected after pull: ok=%v got=%+v err=%v", ok, pulled, err)
	}
}

// TestGenericRefreshAheadAndRememberStaleWrappers verifies typed stale-value helpers preserve callback values.
func TestGenericRefreshAheadAndRememberStaleWrappers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := NewCache(NewMemoryStore(ctx))

	type payload struct {
		Name string `json:"name"`
	}

	v, err := RefreshAhead[payload](context.Background(), c, "ra:typed", time.Second, 200*time.Millisecond, func() (payload, error) {
		return payload{Name: "Ada"}, nil
	})
	if err != nil || v.Name != "Ada" {
		t.Fatalf("RefreshAhead failed: v=%+v err=%v", v, err)
	}
	v, err = RefreshAhead[payload](ctx, c, "ra:typed", time.Second, 200*time.Millisecond, func() (payload, error) {
		return payload{Name: "Grace"}, nil
	})
	if err != nil || v.Name != "Ada" {
		t.Fatalf("RefreshAhead with operation context cached path failed: v=%+v err=%v", v, err)
	}

	rs, usedStale, err := RememberStale[payload](context.Background(), c, "rs:typed", time.Second, 2*time.Second, func() (payload, error) {
		return payload{Name: "Linus"}, nil
	})
	if err != nil || usedStale || rs.Name != "Linus" {
		t.Fatalf("RememberStale failed: usedStale=%v v=%+v err=%v", usedStale, rs, err)
	}
	rs, usedStale, err = RememberStale[payload](ctx, c, "rs:typed", time.Second, 2*time.Second, func() (payload, error) {
		return payload{Name: "Other"}, nil
	})
	if err != nil || usedStale || rs.Name != "Linus" {
		t.Fatalf("RememberStale with operation context cached path failed: usedStale=%v v=%+v err=%v", usedStale, rs, err)
	}
}

// TestGenericWrapperErrorBranches verifies typed wrappers propagate store and codec failures.
func TestGenericWrapperErrorBranches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := NewCache(NewMemoryStore(ctx))

	type payload struct {
		Name string `json:"name"`
	}

	// Decode error path for bound-context Get/Pull.
	if err := c.SetBytes(context.Background(), "bad:json", []byte("not-json"), time.Second); err != nil {
		t.Fatalf("seed bad json failed: %v", err)
	}
	if _, ok, err := Get[payload](ctx, c, "bad:json"); err == nil || ok {
		t.Fatalf("expected bound-context Get decode error, ok=%v err=%v", ok, err)
	}
	if _, ok, err := Pull[payload](ctx, c, "bad:json"); err == nil || ok {
		t.Fatalf("expected bound-context Pull decode error, ok=%v err=%v", ok, err)
	}

	// Encode error path for Set using unsupported JSON type.
	if err := Set[func()](ctx, c, "bad:set", func() {}, time.Second); err == nil {
		t.Fatalf("expected bound-context Set encode error for func value")
	}

	// Nil callback guards for typed wrappers.
	if _, err := RefreshAhead[payload](context.Background(), c, "ra:nil", time.Second, 200*time.Millisecond, nil); err == nil {
		t.Fatalf("expected RefreshAhead nil callback error")
	}
	if _, err := RefreshAhead[payload](ctx, c, "ra:nilctx", time.Second, 200*time.Millisecond, nil); err == nil {
		t.Fatalf("expected RefreshAhead with operation context nil callback error")
	}
	if _, _, err := RememberStale[payload](context.Background(), c, "rs:nil", time.Second, 2*time.Second, nil); err == nil {
		t.Fatalf("expected RememberStale nil callback error")
	}
	if _, _, err := RememberStale[payload](ctx, c, "rs:nilctx", time.Second, 2*time.Second, nil); err == nil {
		t.Fatalf("expected RememberStale with operation context nil callback error")
	}
}

// TestObserverFuncAndErrorStoreDriver verifies function observers and failing stores expose their configured behavior.
func TestObserverFuncAndErrorStoreDriver(t *testing.T) {
	t.Parallel()

	// Nil ObserverFunc should be a no-op.
	var nilObs ObserverFunc
	nilObs.OnCacheOp(context.Background(), CacheOpEvent{Operation: "get", Key: "k", Driver: cachecore.DriverMemory})

	called := false
	ObserverFunc(func(ctx context.Context, event CacheOpEvent) {
		called = true
		if event.Operation != "set" || event.Key != "k" || event.Driver != cachecore.DriverMemory {
			t.Fatalf("unexpected observer payload")
		}
	}).OnCacheOp(context.Background(), CacheOpEvent{Operation: "set", Key: "k", Hit: true, Duration: time.Millisecond, Driver: cachecore.DriverMemory})
	if !called {
		t.Fatalf("observer func was not called")
	}

	e := &errorStore{driver: cachecore.DriverRedis, err: errors.New("boom")}
	if got := e.Driver(); got != cachecore.DriverRedis {
		t.Fatalf("expected driver=%q got=%q", cachecore.DriverRedis, got)
	}
}

// TestEncryptingStoreFlushDelegates verifies encryption leaves whole-store flushing to the wrapped store.
func TestEncryptingStoreFlushDelegates(t *testing.T) {
	t.Parallel()
	base := &spyStore{driver: cachecore.DriverMemory}
	s, err := cachecore.WrapStore(base, cachecore.BaseConfig{EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatalf("WrapStore failed: %v", err)
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
}

// TestNewStoreForDriverBranches verifies driver selection succeeds for built-ins and rejects unknown names.
func TestNewStoreForDriverBranches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	for _, tc := range []struct {
		name   string
		driver cachecore.Driver
		want   cachecore.Driver
	}{
		{"memory", cachecore.DriverMemory, cachecore.DriverMemory},
		{"file", cachecore.DriverFile, cachecore.DriverFile},
		{"null", cachecore.DriverNull, cachecore.DriverNull},
		{"redis_removed", cachecore.DriverRedis, cachecore.DriverRedis},
		{"nats_removed", cachecore.DriverNATS, cachecore.DriverNATS},
		{"memcached_removed", cachecore.DriverMemcached, cachecore.DriverMemcached},
		{"dynamo_removed", cachecore.DriverDynamo, cachecore.DriverDynamo},
		{"sql_removed", cachecore.DriverSQL, cachecore.DriverSQL},
		{"unknown", cachecore.Driver("wat"), cachecore.Driver("wat")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := StoreConfig{}
			if tc.driver == cachecore.DriverFile {
				cfg.FileDir = t.TempDir()
			}
			store := newStoreForDriver(ctx, tc.driver, cfg)
			if got := store.Driver(); got != tc.want {
				t.Fatalf("expected driver=%q got=%q", tc.want, got)
			}
		})
	}

	// Invalid encryption config returns an errorStore branch from newStoreForDriver.
	store := newStoreForDriver(ctx, cachecore.DriverMemory, StoreConfig{
		BaseConfig: cachecore.BaseConfig{EncryptionKey: []byte("short")},
	})
	if _, ok, err := store.Get(ctx, "k"); err == nil || ok {
		t.Fatalf("expected errorStore get failure for invalid encryption config, ok=%v err=%v", ok, err)
	}
}
