package rediscache

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/cachetest"
)

// TestNewNilClientErrors verifies construction fails fast when no Redis client is supplied.
func TestNewNilClientErrors(t *testing.T) {
	cacheStore := New(Config{})
	if err := cacheStore.Ready(context.Background()); err == nil {
		t.Fatalf("expected ready error when redis client is nil")
	}
	if _, _, err := cacheStore.Get(context.Background(), "k"); err == nil {
		t.Fatalf("expected get error when redis client is nil")
	}
	if err := cacheStore.Set(context.Background(), "k", []byte("v"), 0); err == nil {
		t.Fatalf("expected set error when redis client is nil")
	}
	if err := cacheStore.Delete(context.Background(), "k"); err == nil {
		t.Fatalf("expected delete error when redis client is nil")
	}
	if _, err := cacheStore.Add(context.Background(), "k", []byte("v"), 0); err == nil {
		t.Fatalf("expected add error when redis client is nil")
	}
	if _, err := cacheStore.Increment(context.Background(), "k", 1, 0); err == nil {
		t.Fatalf("expected increment error when redis client is nil")
	}
	if _, err := cacheStore.Decrement(context.Background(), "k", 1, 0); err == nil {
		t.Fatalf("expected decrement error when redis client is nil")
	}
	impl := cacheStore.(*store)
	if acquired, err := impl.LockAcquire(context.Background(), "k", []byte("owner"), time.Minute); acquired || err == nil {
		t.Fatalf("expected lock acquire error when redis client is nil")
	}
	if released, err := impl.LockRelease(context.Background(), "k", []byte("owner")); released || err == nil {
		t.Fatalf("expected lock release error when redis client is nil")
	}
	if err := cacheStore.DeleteMany(context.Background(), "a", "b"); err == nil {
		t.Fatalf("expected delete many error when redis client is nil")
	}
	if err := cacheStore.Flush(context.Background()); err == nil {
		t.Fatalf("expected flush error when redis client is nil")
	}
}

// TestNewAppliesShapingConfiguration verifies the driver honors shared BaseConfig fields.
func TestNewAppliesShapingConfiguration(t *testing.T) {
	client := newTestClient(t)
	store := New(Config{
		Client: client,
		BaseConfig: cachecore.BaseConfig{
			Compression:   cachecore.CompressionGzip,
			EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
		},
	})
	ctx := context.Background()
	if err := store.Set(ctx, "secret", []byte("payload"), time.Minute); err != nil {
		t.Fatalf("set shaped value: %v", err)
	}
	if raw := mustRead(t, client, "app:secret"); !strings.HasPrefix(raw, "CMP1") {
		t.Fatalf("persisted value is not shaped: %x", raw)
	}
	got, ok, err := store.Get(ctx, "secret")
	if err != nil || !ok || string(got) != "payload" {
		t.Fatalf("shaped round trip: got=%q ok=%v err=%v", got, ok, err)
	}
}

// TestNewShapingConfigFailureFailsClosed verifies Store-only construction preserves the config error.
func TestNewShapingConfigFailureFailsClosed(t *testing.T) {
	store := New(Config{BaseConfig: cachecore.BaseConfig{EncryptionKey: []byte("short")}})
	if err := store.Ready(context.Background()); !errors.Is(err, cachecore.ErrEncryptionKey) {
		t.Fatalf("Ready error = %v, want ErrEncryptionKey", err)
	}
}

// TestLockReleaseRequiresCurrentOwner verifies Redis never deletes a successor's lock value.
func TestLockReleaseRequiresCurrentOwner(t *testing.T) {
	client := newTestClient(t)
	store := New(Config{Client: client}).(*store)
	ctx := context.Background()
	owner := []byte("owner")
	if acquired, err := store.LockAcquire(ctx, "lock:key", owner, time.Minute); err != nil || !acquired {
		t.Fatalf("LockAcquire() = %v, %v", acquired, err)
	}
	if released, err := store.LockRelease(ctx, "lock:key", []byte("stale")); err != nil || released {
		t.Fatalf("stale LockRelease() = %v, %v", released, err)
	}
	if released, err := store.LockRelease(ctx, "lock:key", owner); err != nil || !released {
		t.Fatalf("owner LockRelease() = %v, %v", released, err)
	}
}

// TestNewWithAddrCreatesClient verifies address-based construction owns a usable Redis client.
func TestNewWithAddrCreatesClient(t *testing.T) {
	s := New(Config{Addr: "127.0.0.1:6379"})
	impl, ok := s.(*store)
	if !ok {
		t.Fatalf("expected *store, got %T", s)
	}
	if impl.client == nil {
		t.Fatalf("expected client to be auto-created when Addr is set")
	}
}

// TestDatabaseSelection verifies that authentication and database selection survive dialing.
func TestDatabaseSelection(t *testing.T) {
	c := newTestClient(t)
	c.srv.RequireAuth("password")
	store := New(Config{Addr: c.srv.Addr(), Password: "password", DB: 2})
	if err := store.Set(t.Context(), "key", []byte("value"), time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if got := c.srv.DB(2).TTL("app:key"); got != time.Millisecond {
		t.Fatal(got)
	}
}

// TestOperationsWithStubClient verifies Redis commands implement the complete store operation contract.
func TestOperationsWithStubClient(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if err := store.Ready(ctx); err != nil {
		t.Fatalf("ready failed: %v", err)
	}

	if err := store.Set(ctx, "alpha", []byte("one"), 0); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	body, ok, err := store.Get(ctx, "alpha")
	if err != nil || !ok || string(body) != "one" {
		t.Fatalf("unexpected get result: ok=%v err=%v body=%s", ok, err, string(body))
	}

	created, err := store.Add(ctx, "alpha", []byte("two"), 0)
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if created {
		t.Fatalf("expected add false when key exists")
	}

	val, err := store.Increment(ctx, "counter", 2, time.Second)
	if err != nil || val != 2 {
		t.Fatalf("increment failed: val=%d err=%v", val, err)
	}
	val, err = store.Decrement(ctx, "counter", 1, time.Second)
	if err != nil || val != 1 {
		t.Fatalf("decrement failed: val=%d err=%v", val, err)
	}
	if ttl := client.srv.TTL("pfx:counter"); ttl != time.Second {
		t.Fatalf("expected expire to be set, got %v", ttl)
	}

	if val, err := store.Increment(ctx, "defaultttl", 1, 0); err != nil || val != 1 {
		t.Fatalf("increment with default ttl failed: val=%d err=%v", val, err)
	}
	if ttl := client.srv.TTL("pfx:defaultttl"); ttl != defaultTTL {
		t.Fatalf("expected default ttl to be applied, got %v", ttl)
	}

	if err := store.Delete(ctx, "alpha"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if err := store.DeleteMany(ctx); err != nil {
		t.Fatalf("delete many empty failed: %v", err)
	}
	if err := store.Set(ctx, "a", []byte("1"), 0); err != nil {
		t.Fatalf("set a failed: %v", err)
	}
	if err := store.Set(ctx, "b", []byte("2"), 0); err != nil {
		t.Fatalf("set b failed: %v", err)
	}
	if err := store.DeleteMany(ctx, "a", "b"); err != nil {
		t.Fatalf("delete many failed: %v", err)
	}

	if err := store.Set(ctx, "flushme", []byte("x"), 0); err != nil {
		t.Fatalf("set failed: %v", err)
	}
	if err := store.Flush(ctx); err != nil {
		t.Fatalf("flush failed: %v", err)
	}
	if _, ok, err := store.Get(ctx, "flushme"); err != nil || ok {
		t.Fatalf("expected flushed key to be gone")
	}
}

// TestReadyErrorPropagation verifies ping failures remain visible to readiness callers.
func TestReadyErrorPropagation(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	client.fail = "PING"
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if err := store.Ready(ctx); err == nil {
		t.Fatalf("expected ping error")
	}
}

// TestGetMissing verifies Redis nil responses normalize to cache misses.
func TestGetMissing(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	_, ok, err := store.Get(ctx, "missing")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatalf("expected ok=false for missing key")
	}
}

// TestExpireError verifies counter TTL refresh failures are not ignored.
func TestExpireError(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	client.evalErr = redis.Error("ERR unknown command 'EVAL'")
	client.fail = "PEXPIRE"
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if _, err := store.Increment(ctx, "k", 1, time.Second); err == nil {
		t.Fatalf("expected expire error")
	}
}

// TestErrorPropagation verifies command failures survive each Redis store boundary.
func TestErrorPropagation(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	client.fail = "GET"
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if _, _, err := store.Get(ctx, "k"); err == nil {
		t.Fatalf("expected get error")
	}

	client = newTestClient(t)
	client.fail = "SET"
	store = New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if _, err := store.Add(ctx, "k", []byte("v"), time.Second); err == nil {
		t.Fatalf("expected add error")
	}

	client = newTestClient(t)
	client.evalErr = redis.Error("ERR unknown command 'EVAL'")
	client.fail = "INCRBY"
	store = New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if _, err := store.Increment(ctx, "k", 1, time.Second); err == nil {
		t.Fatalf("expected incr error")
	}

	client = newTestClient(t)
	client.fail = "SCAN"
	store = New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if err := store.Flush(ctx); err == nil {
		t.Fatalf("expected flush scan error")
	}

	client = newTestClient(t)
	client.fail = "DEL"
	_ = client.srv.Set("pfx:a", "1")
	store = New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "pfx"}})
	if err := store.Flush(ctx); err == nil {
		t.Fatalf("expected flush delete error")
	}
}

// TestStoreContractWithStubClient verifies the stubbed Redis backend satisfies the shared store suite.
func TestStoreContractWithStubClient(t *testing.T) {
	client := newTestClient(t)
	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			case <-time.After(10 * time.Millisecond):
				client.srv.FastForward(10 * time.Millisecond)
			}
		}
	}()
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "contract"}})
	cachetest.RunStoreContract(t, store, cachetest.Options{
		CaseName: t.Name(),
		TTL:      50 * time.Millisecond,
		TTLWait:  120 * time.Millisecond,
	})
}

// TestLiteralNamespace ensures glob characters never broaden a destructive scan.
func TestLiteralNamespace(t *testing.T) {
	client := newTestClient(t)
	store := New(Config{Client: client, BaseConfig: cachecore.BaseConfig{Prefix: "tenant*"}})
	if err := store.Set(t.Context(), "entry", []byte("mine"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := client.srv.Set("tenantB:entry", "theirs"); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if client.srv.Exists("tenant*:entry") || !client.srv.Exists("tenantB:entry") {
		t.Fatalf("unexpected keys %v", client.srv.Keys())
	}
}

// TestClosedPool ensures pool errors never turn into ordinary cache misses.
func TestClosedPool(t *testing.T) {
	client := newTestClient(t)
	store := New(Config{Client: client})
	_ = client.Close()
	if _, ok, err := store.Get(t.Context(), "missing"); err == nil || ok {
		t.Fatalf("Get returned %v, %v", ok, err)
	}
}

// TestInspectRedisNamespace exercises paginated scans without exposing keys outside the configured prefix.
func TestInspectRedisNamespace(t *testing.T) {
	client := newTestClient(t)
	s := New(Config{Client: client}).(*store)
	if !s.Capabilities().CanList {
		t.Fatal("listing unavailable")
	}
	for _, key := range []string{"app:b", "app:a", "other:c"} {
		if err := client.srv.Set(key, "value"); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	page, err := s.ListPage(ctx, cachecore.ListPageOptions{Limit: 1})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Key != "a" || !page.HasMore {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	last, err := s.ListPage(ctx, cachecore.ListPageOptions{Limit: 1, Cursor: page.NextCursor})
	if err != nil || len(last.Entries) != 1 || last.Entries[0].Key != "b" || last.HasMore {
		t.Fatalf("last page = %+v, %v", last, err)
	}
	if _, err := s.ListPage(ctx, cachecore.ListPageOptions{Cursor: "!"}); err == nil {
		t.Fatal("invalid cursor accepted")
	}
	client.fail = "SCAN"
	if _, err := s.ListPage(ctx, cachecore.ListPageOptions{}); err == nil {
		t.Fatal("missing scan failure")
	}
}

// TestLeasePrecision ensures millisecond conversion never shortens an owner lease.
func TestLeasePrecision(t *testing.T) {
	client := newTestClient(t)
	s := New(Config{Client: client}).(*store)
	ok, err := s.LockAcquire(t.Context(), "lease", []byte("owner"), 1900*time.Microsecond)
	if !ok || err != nil {
		t.Fatalf("acquire = %v, %v", ok, err)
	}
	if ttl := client.srv.TTL("app:lease"); ttl != 2*time.Millisecond {
		t.Fatalf("lease TTL = %v", ttl)
	}
}

// TestIncrementNeverReplays prevents double increments after a lost response or partial script failure.
func TestIncrementNeverReplays(t *testing.T) {
	for _, failure := range []error{errors.New("connection reset"), redis.Error("NOPERM counter expiry denied"), redis.Error("ERR script failed after INCRBY")} {
		client := newTestClient(t)
		client.evalErr = failure
		s := New(Config{Client: client})
		if _, err := s.Increment(context.Background(), "count", 1, 0); !errors.Is(err, failure) || client.srv.Exists("app:count") {
			t.Fatalf("unexpected retry for %v: %v", failure, err)
		}
	}
}

// TestCommandCancellation keeps empty-context speedups from bypassing request cancellation.
func TestCommandCancellation(t *testing.T) {
	client := newTestClient(t)
	s := New(Config{Addr: client.srv.Addr()})
	if err := s.Set(context.Background(), "key", []byte("before"), 0); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Set(ctx, "key", []byte("after"), 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled set: %v", err)
	}
	if got := mustRead(t, client, "app:key"); got != "before" {
		t.Fatalf("canceled write stored %q", got)
	}
}

// TestMetadataBatches checks filtering, pagination and zero-length values across pipeline boundaries.
func TestMetadataBatches(t *testing.T) {
	client := newTestClient(t)
	s := New(Config{Client: client}).(*store)
	const count = 260
	for i := range count {
		if err := client.srv.Set(fmt.Sprintf("app:page%03d", i), strings.Repeat("x", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.srv.Lpush("app:page010x", "z"); err != nil {
		t.Fatal(err)
	}
	if err := client.srv.Set("app:aaa", "other"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 50, 100, 150, 250, count} {
		page, err := s.ListPage(t.Context(), cachecore.ListPageOptions{Query: "page", Cursor: strconv.Itoa(n), Limit: 50})
		if err != nil || len(page.Entries) != min(50, count-n) || page.HasMore != (n+50 < count) {
			t.Fatalf("offset %d: %+v, %v", n, page, err)
		}
		for i, e := range page.Entries {
			if e.SizeBytes != i+n || e.Key != fmt.Sprintf("page%03d", i+n) {
				t.Fatalf("wrong metadata %+v at %d", e, i+n)
			}
		}
	}
	sizes, err := s.pageSizes(t.Context(), []string{"app:page000", "app:expired"})
	if err != nil || len(sizes) != 2 || sizes[0] != 0 || sizes[1] != -1 {
		t.Fatalf("empty and missing: %v, %v", sizes, err)
	}
	client.fail = "GET"
	if _, err := s.ListPage(t.Context(), cachecore.ListPageOptions{}); err == nil {
		t.Fatal("ignored metadata read error")
	}
	if _, err := s.ListPage(t.Context(), cachecore.ListPageOptions{Query: "page1"}); err != nil {
		t.Fatalf("unexpected GET for a nonempty value: %v", err)
	}
}

// TestMetadataFailures prevents partial pipeline responses from masquerading as a complete page.
func TestMetadataFailures(t *testing.T) {
	for _, failure := range []string{"STRLEN", "drain", "short"} {
		t.Run(failure, func(t *testing.T) {
			client := newTestClient(t)
			client.fail = failure
			s := New(Config{Client: client}).(*store)
			if err := client.srv.Set("app:k", "value"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ListPage(t.Context(), cachecore.ListPageOptions{}); err == nil {
				t.Fatal("expected pipeline failure")
			}
		})
	}
	client := newTestClient(t)
	s := New(Config{Client: client}).(*store)
	_ = client.Close()
	if _, err := s.pageSizes(t.Context(), []string{"app:k"}); err == nil {
		t.Fatal("closed pool accepted")
	}
}

// TestCounterWithoutScripting preserves existing deployments restricted to native counter operations.
func TestCounterWithoutScripting(t *testing.T) {
	client := newTestClient(t)
	client.evalErr = redis.Error("NOPERM this user has no permissions to run the 'eval' command")
	s := New(Config{Client: client})
	got, err := s.Increment(t.Context(), "k", 7, time.Minute)
	if err != nil || got != 7 || client.srv.TTL("app:k") != time.Minute {
		t.Fatalf("increment=%d err=%v ttl=%v", got, err, client.srv.TTL("app:k"))
	}
}
