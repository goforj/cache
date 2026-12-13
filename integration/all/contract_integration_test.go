//go:build integration

// Package all exercises the shared cache contract against every integration backend.
package all

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/nats-io/nats.go"
	testcontainers "github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"goforj.dev/cache"
	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/cachetest"
	"goforj.dev/cache/driver/dynamocache"
	"goforj.dev/cache/driver/memcachedcache"
	"goforj.dev/cache/driver/mysqlcache"
	"goforj.dev/cache/driver/natscache"
	"goforj.dev/cache/driver/postgrescache"
	"goforj.dev/cache/driver/rediscache"
	"goforj.dev/cache/driver/sqlitecache"
)

type storeFactory struct {
	name      string
	new       func(t *testing.T) (cachetest.Store, func())
	opts      cachetest.Options
	inspector bool
}

// TestStoreContract_AllDrivers applies the shared store contract to every selected backend.
func TestStoreContract_AllDrivers(t *testing.T) {
	fixtures := integrationFixtures(t)

	if len(fixtures) == 0 {
		t.Skip("no integration drivers selected")
	}

	for _, fx := range fixtures {
		fx := fx
		t.Run(fx.name, func(t *testing.T) {
			store, cleanup := fx.new(t)
			t.Cleanup(cleanup)

			opts := fx.opts
			opts.CaseName = t.Name()
			cachetest.RunStoreContract(t, store, opts)
			if fx.inspector {
				cachetest.RunInspectorContract(t, store)
				switch fx.name {
				case "mysqlcache", "postgrescache", "sqlitecache":
					testLivePages(t, store)
				}
			}
		})
	}
}

// TestObserverContextPropagation_AllDrivers verifies each backend preserves operation context for observers.
func TestObserverContextPropagation_AllDrivers(t *testing.T) {
	fixtures := integrationFixtures(t)
	if len(fixtures) == 0 {
		t.Skip("no integration drivers selected")
	}

	for _, fx := range fixtures {
		fx := fx
		t.Run(fx.name, func(t *testing.T) {
			store, cleanup := fx.new(t)
			t.Cleanup(cleanup)

			type ctxKey string
			const key ctxKey = "observer-context"
			ctx := context.WithValue(context.Background(), key, fx.name)
			got := make(chan string, 1)

			c := cache.NewCache(store).WithObserver(cache.ObserverFunc(func(obsCtx context.Context, event cache.CacheOpEvent) {
				if event.Operation == "set" && event.Key == "ctx:key" {
					value, _ := obsCtx.Value(key).(string)
					select {
					case got <- value:
					default:
					}
				}
			}))

			if err := c.SetBytes(ctx, "ctx:key", []byte("v"), time.Minute); err != nil {
				t.Fatalf("SetBytes returned error: %v", err)
			}

			select {
			case value := <-got:
				if value != fx.name {
					t.Fatalf("observer ctx value = %q, want %q", value, fx.name)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for observer context propagation")
			}
		})
	}
}

// TestLockOwnerSafety_AllDrivers verifies expired owners cannot remove successor locks on every selected backend.
func TestLockOwnerSafety_AllDrivers(t *testing.T) {
	fixtures := integrationFixtures(t)
	if len(fixtures) == 0 {
		t.Skip("no integration drivers selected")
	}
	for _, fixture := range fixtures {
		fixture := fixture
		t.Run(fixture.name, func(t *testing.T) {
			store, cleanup := fixture.new(t)
			t.Cleanup(cleanup)
			if store.Driver() == cachecore.DriverNull {
				t.Skip("null store intentionally admits every lock")
			}
			ttl := 300 * time.Millisecond
			wait := 400 * time.Millisecond
			if store.Driver() == cachecore.DriverMemcached {
				ttl = time.Second
				wait = 1500 * time.Millisecond
			}
			key := "integration:lock:owner-safe"
			first := cache.NewCache(store).NewLockHandle(key, ttl)
			if locked, err := first.Acquire(context.Background()); err != nil || !locked {
				t.Fatalf("first owner acquire failed: locked=%v err=%v", locked, err)
			}
			time.Sleep(wait)
			second := cache.NewCache(store).NewLockHandle(key, ttl)
			if locked, err := second.Acquire(context.Background()); err != nil || !locked {
				t.Fatalf("second owner acquire failed: locked=%v err=%v", locked, err)
			}
			if err := first.Release(context.Background()); err != nil {
				t.Fatalf("stale owner release failed: %v", err)
			}
			contender := cache.NewCache(store).NewLockHandle(key, ttl)
			if locked, err := contender.Acquire(context.Background()); err != nil || locked {
				t.Fatalf("stale owner removed successor lock: locked=%v err=%v", locked, err)
			}
		})
	}
}

// integrationFixtures builds factories for every selected local or container-backed driver.
func integrationFixtures(t *testing.T) []storeFactory {
	t.Helper()

	var fixtures []storeFactory

	if integrationDriverEnabled("null") {
		fixtures = append(fixtures, storeFactory{
			name: "null",
			new: func(t *testing.T) (cachetest.Store, func()) {
				return cache.NewNullStore(context.Background()), func() {}
			},
			opts: cachetest.Options{NullSemantics: true},
		})
	}

	if integrationDriverEnabled("file") {
		fixtures = append(fixtures, storeFactory{
			name: "file",
			new: func(t *testing.T) (cachetest.Store, func()) {
				return cache.NewFileStore(context.Background(), t.TempDir()), func() {}
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("memory") {
		fixtures = append(fixtures, storeFactory{
			name: "memory",
			new: func(t *testing.T) (cachetest.Store, func()) {
				return cache.NewMemoryStore(context.Background()), func() {}
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("dynamodb") || integrationDriverEnabled("dynamocache") {
		fixtures = append(fixtures, storeFactory{
			name: "dynamocache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				ctx := context.Background()
				container, endpoint := startDynamoContainer(t, ctx)
				store, err := dynamocache.New(ctx, dynamocache.Config{
					BaseConfig: cachecore.BaseConfig{Prefix: "itest", DefaultTTL: 2 * time.Second},
					Endpoint:   endpoint,
					Region:     "us-east-1",
					Table:      "cache_entries",
				})
				if err != nil {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
					t.Fatalf("create dynamo store: %v", err)
				}
				cleanup := func() {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
				}
				return store, cleanup
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("redis") || integrationDriverEnabled("rediscache") {
		fixtures = append(fixtures, storeFactory{
			name: "rediscache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				ctx := context.Background()
				container, addr := startRedisContainer(t, ctx)
				client := &redis.Pool{MaxIdle: 8, DialContext: func(ctx context.Context) (redis.Conn, error) { return redis.DialContext(ctx, "tcp", addr) }}
				store := rediscache.New(rediscache.Config{
					BaseConfig: cachecore.BaseConfig{DefaultTTL: 2 * time.Second, Prefix: "itest"},
					Client:     client,
				})
				cleanup := func() {
					_ = client.Close()
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
				}
				return store, cleanup
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("memcached") || integrationDriverEnabled("memcachedcache") {
		fixtures = append(fixtures, storeFactory{
			name: "memcachedcache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				ctx := context.Background()
				container, addr := startMemcachedContainer(t, ctx)
				store := memcachedcache.New(memcachedcache.Config{
					BaseConfig:       cachecore.BaseConfig{DefaultTTL: 2 * time.Second, Prefix: "itest"},
					Addresses:        []string{addr},
					AllowServerFlush: true,
				})
				cleanup := func() {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
				}
				return store, cleanup
			},
			opts: cachetest.Options{
				SkipCloneCheck: true,
				TTL:            time.Second,
				TTLWait:        1500 * time.Millisecond,
			},
		})
	}

	if integrationDriverEnabled("nats") || integrationDriverEnabled("natscache") {
		fixtures = append(fixtures, storeFactory{
			name: "natscache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				ctx := context.Background()
				container, addr := startNATSContainer(t, ctx)
				nc, err := nats.Connect("nats://" + addr)
				if err != nil {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
					t.Fatalf("connect nats: %v", err)
				}
				js, err := nc.JetStream()
				if err != nil {
					_ = nc.Drain()
					nc.Close()
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
					t.Fatalf("jetstream nats: %v", err)
				}
				bucket := "cache_" + strings.NewReplacer("/", "_", ":", "_").Replace(t.Name())
				kv, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bucket, History: 1})
				if err != nil {
					_ = nc.Drain()
					nc.Close()
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
					t.Fatalf("create nats kv bucket: %v", err)
				}
				store := natscache.New(natscache.Config{
					BaseConfig: cachecore.BaseConfig{DefaultTTL: 2 * time.Second, Prefix: "itest"},
					KeyValue:   kv,
				})
				cleanup := func() {
					_ = js.DeleteKeyValue(bucket)
					_ = nc.Drain()
					nc.Close()
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
				}
				return store, cleanup
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("sql") || integrationDriverEnabled("sqlcore") || integrationDriverEnabled("sqlcache") || integrationDriverEnabled("sql_sqlite") || integrationDriverEnabled("sqlcache_sqlite") || integrationDriverEnabled("sqlitecache") {
		fixtures = append(fixtures, storeFactory{
			name: "sqlitecache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				store, err := sqlitecache.New(sqlitecache.Config{
					BaseConfig: cachecore.BaseConfig{DefaultTTL: 2 * time.Second, Prefix: "itest"},
					DSN:        "file::memory:?cache=shared",
					Table:      "cache_entries",
				})
				if err != nil {
					t.Fatalf("create sql sqlite store: %v", err)
				}
				return store, func() {}
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("sql_postgres") || integrationDriverEnabled("sqlcache_postgres") || integrationDriverEnabled("postgrescache") {
		fixtures = append(fixtures, storeFactory{
			name: "postgrescache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				ctx := context.Background()
				container, addr := startPostgresContainer(t, ctx)
				dsn := "postgres://user:pass@" + addr + "/app?sslmode=disable"
				store, err := retryStoreInit(5*time.Second, 100*time.Millisecond, func() (cachetest.Store, error) {
					return postgrescache.New(postgrescache.Config{
						BaseConfig: cachecore.BaseConfig{DefaultTTL: 2 * time.Second, Prefix: "itest"},
						DSN:        dsn,
						Table:      "cache_entries",
					})
				})
				if err != nil {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
					t.Fatalf("create sql postgres store: %v", err)
				}
				cleanup := func() {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
				}
				return store, cleanup
			},
			inspector: true,
		})
	}

	if integrationDriverEnabled("sql_mysql") || integrationDriverEnabled("sqlcache_mysql") || integrationDriverEnabled("mysqlcache") {
		fixtures = append(fixtures, storeFactory{
			name: "mysqlcache",
			new: func(t *testing.T) (cachetest.Store, func()) {
				ctx := context.Background()
				container, addr := startMySQLContainer(t, ctx)
				dsn := "user:pass@tcp(" + addr + ")/app?parseTime=true"
				store, err := retryStoreInit(5*time.Second, 100*time.Millisecond, func() (cachetest.Store, error) {
					return mysqlcache.New(mysqlcache.Config{
						BaseConfig: cachecore.BaseConfig{DefaultTTL: 2 * time.Second, Prefix: "itest"},
						DSN:        dsn,
						Table:      "cache_entries",
					})
				})
				if err != nil {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
					t.Fatalf("create sql mysql store: %v", err)
				}
				cleanup := func() {
					shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = container.Terminate(shutdownCtx)
				}
				return store, cleanup
			},
			inspector: true,
		})
	}
	return fixtures
}

// integrationDriverEnabled reports whether the normalized driver selector includes a name.
func integrationDriverEnabled(name string) bool {
	return selectedIntegrationDrivers()[strings.ToLower(name)]
}

// retryStoreInit tolerates the brief connection failures that follow container readiness.
func retryStoreInit(timeout, interval time.Duration, fn func() (cachetest.Store, error)) (cachetest.Store, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		store, err := fn()
		if err == nil {
			return store, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return nil, lastErr
		}
		time.Sleep(interval)
	}
}

// selectedIntegrationDrivers expands the integration environment selector into backend aliases.
func selectedIntegrationDrivers() map[string]bool {
	selected := map[string]bool{
		"null":              true,
		"file":              true,
		"memory":            true,
		"dynamodb":          true,
		"dynamocache":       true,
		"redis":             true,
		"rediscache":        true,
		"memcached":         true,
		"memcachedcache":    true,
		"nats":              true,
		"natscache":         true,
		"sql":               true,
		"sqlcore":           true,
		"sqlcache":          true,
		"sqlitecache":       true,
		"sql_sqlite":        true,
		"sqlcache_sqlite":   true,
		"postgrescache":     true,
		"sql_postgres":      true,
		"sqlcache_postgres": true,
		"mysqlcache":        true,
		"sql_mysql":         true,
		"sqlcache_mysql":    true,
	}
	value := strings.TrimSpace(strings.ToLower(os.Getenv("INTEGRATION_DRIVER")))
	if value == "" || value == "all" {
		return selected
	}
	for key := range selected {
		selected[key] = false
	}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		selected[part] = true
	}
	return selected
}

// startRedisContainer launches Redis and returns its externally reachable address.
func startRedisContainer(t *testing.T, ctx context.Context) (testcontainers.Container, string) {
	t.Helper()

	req := testcontainers.ContainerRequest{
		Image:        "redis:7-bookworm",
		ExposedPorts: []string{"6379/tcp"},
		WaitingFor:   wait.ForListeningPort("6379/tcp").WithStartupTimeout(30 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start redis container: %v", err)
	}
	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("redis container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "6379/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("redis container port: %v", err)
	}
	return container, net.JoinHostPort(host, port.Port())
}

// startDynamoContainer launches DynamoDB Local and returns its HTTP endpoint.
func startDynamoContainer(t *testing.T, ctx context.Context) (testcontainers.Container, string) {
	t.Helper()
	req := testcontainers.ContainerRequest{
		Image:        "amazon/dynamodb-local:latest",
		ExposedPorts: []string{"8000/tcp"},
		WaitingFor:   wait.ForListeningPort("8000/tcp").WithStartupTimeout(45 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start dynamodb-local container: %v", err)
	}
	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("dynamodb-local container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "8000/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("dynamodb-local container port: %v", err)
	}
	return container, "http://" + net.JoinHostPort(host, port.Port())
}

// startMemcachedContainer launches Memcached and returns its externally reachable address.
func startMemcachedContainer(t *testing.T, ctx context.Context) (testcontainers.Container, string) {
	t.Helper()

	req := testcontainers.ContainerRequest{
		Image:        "memcached:1.6-bookworm",
		ExposedPorts: []string{"11211/tcp"},
		WaitingFor:   wait.ForListeningPort("11211/tcp").WithStartupTimeout(30 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start memcached container: %v", err)
	}
	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("memcached container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "11211/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("memcached container port: %v", err)
	}
	return container, net.JoinHostPort(host, port.Port())
}

// startNATSContainer launches a JetStream-enabled NATS server and returns its address.
func startNATSContainer(t *testing.T, ctx context.Context) (testcontainers.Container, string) {
	t.Helper()

	req := testcontainers.ContainerRequest{
		Image:        "nats:2",
		Cmd:          []string{"-js"},
		ExposedPorts: []string{"4222/tcp"},
		// The readiness log can appear before Docker exposes the host port.
		WaitingFor: wait.ForAll(
			wait.ForLog("Server is ready"),
			wait.ForListeningPort("4222/tcp").SkipInternalCheck(),
		).WithDeadline(30 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start nats container: %v", err)
	}
	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("nats container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "4222/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("nats container port: %v", err)
	}
	return container, net.JoinHostPort(host, port.Port())
}

// startPostgresContainer launches PostgreSQL and returns its externally reachable address.
func startPostgresContainer(t *testing.T, ctx context.Context) (testcontainers.Container, string) {
	t.Helper()
	req := testcontainers.ContainerRequest{
		Image:        "postgres:16-bookworm",
		Env:          map[string]string{"POSTGRES_PASSWORD": "pass", "POSTGRES_USER": "user", "POSTGRES_DB": "app"},
		ExposedPorts: []string{"5432/tcp"},
		WaitingFor:   wait.ForListeningPort("5432/tcp").WithStartupTimeout(60 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("postgres container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("postgres container port: %v", err)
	}
	return container, net.JoinHostPort(host, port.Port())
}

// startMySQLContainer launches MySQL and returns its externally reachable address.
func startMySQLContainer(t *testing.T, ctx context.Context) (testcontainers.Container, string) {
	t.Helper()
	req := testcontainers.ContainerRequest{
		Image: "mysql:8",
		Env: map[string]string{
			"MYSQL_ROOT_PASSWORD": "pass",
			"MYSQL_DATABASE":      "app",
			"MYSQL_USER":          "user",
			"MYSQL_PASSWORD":      "pass",
		},
		ExposedPorts: []string{"3306/tcp"},
		WaitingFor: wait.ForAll(
			wait.ForListeningPort("3306/tcp").WithStartupTimeout(90*time.Second),
			wait.ForLog("ready for connections").WithOccurrence(2).WithStartupTimeout(90*time.Second),
		),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("start mysql container: %v", err)
	}
	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("mysql container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "3306/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("mysql container port: %v", err)
	}
	return container, net.JoinHostPort(host, port.Port())
}

// testLivePages checks SQL pagination against an expired prefix and binary payloads.
func testLivePages(t *testing.T, store cachetest.Store) {
	t.Helper()
	value := []byte("é\x00foo")
	for _, k := range []string{"page-a", "page-b", "page-c", "page-d"} {
		ttl := time.Hour
		if k < "page-c" {
			ttl = time.Millisecond
		}
		if err := store.Set(t.Context(), k, value, ttl); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(15 * time.Millisecond)
	opts := cachecore.ListPageOptions{Query: "page-", Limit: 1}
	for i, key := range []string{"page-c", "page-d"} {
		page, err := store.(cachecore.Inspector).ListPage(t.Context(), opts)
		if err != nil || len(page.Entries) != 1 || page.Entries[0].Key != key || page.Entries[0].SizeBytes != len(value) || page.HasMore != (i == 0) {
			t.Fatalf("want %s, got %+v, %v", key, page, err)
		}
		opts.Cursor = page.NextCursor
	}
}
