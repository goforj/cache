# Production Guide

This guide covers practical defaults and operational patterns for running cache in production.

## Recommended Defaults

- Use explicit prefixes for shared backends:
  - example: `cachecore.BaseConfig{Prefix: "billing:v1"}`
- Set a non-zero default TTL at store construction:
  - example: 5 to 15 minutes for read-mostly metadata
- Use backend-specific strengths:
  - memory/file for local or single-node use
  - `driver/rediscache`, `driver/memcachedcache`, `driver/natscache`, `driver/dynamocache`
  - `driver/sqlitecache`, `driver/postgrescache`, `driver/mysqlcache` (with `driver/sqlcore` as the shared SQL implementation)
- Enable shaping controls where needed:
  - `BaseConfig.Compression = cachecore.CompressionGzip` for larger payloads
  - `BaseConfig.MaxValueBytes = ...` to enforce payload budgets
  - `BaseConfig.EncryptionKey = ...` for at-rest value protection

Example optional-driver construction shape:

```go
cfg := rediscache.Config{
	BaseConfig: cachecore.BaseConfig{
		DefaultTTL: 10 * time.Minute,
		Prefix:     "billing:v1",
	},
	Addr: "127.0.0.1:6379",
}
store := rediscache.New(cfg)
c := cache.NewCache(store)
```

## Driver Connections And Rollout

SQL store constructors open a database pool, check connectivity, create the cache table if needed, and prepare statements. Construct the store once per application lifetime. For SQL and Memcached, call `Close` through `io.Closer` after the application stops using the store. Memcached opens sockets on first use and applies a three-second I/O deadline, shortened by the operation context when applicable. The NATS driver borrows the caller's JetStream bucket. Its owner closes the NATS connection.

SQL `Flush` clears the configured prefix. When stores share a resource, choose non-overlapping prefixes: `billing:v1` and `billing:v2` are distinct, while `billing` shares a key boundary with both.

Memcached has a server-wide flush operation. `Flush` returns an error by default. For dedicated peers, set `AllowServerFlush: true` to clear every configured server, including all prefixes. Shared servers should use known-key deletion or a new versioned prefix for invalidation.

When upgrading an existing multi-server Memcached deployment, drain old clients before relying on shared locks or rate limits. Older clients route each request independently. Expect cold cache misses when the upgrade or a peer-set change moves keys. Drain old PostgreSQL cache clients before relying on atomic initialization of new shared counters.

## Key Naming And Versioning

Use structured keys so invalidation and migrations are predictable:

- `{service}:{domain}:{entity}:{id}`
- include schema/version segment when payload shape can change:
  - `billing:v2:invoice:12345`

Guidelines:

- Keep keys deterministic and lowercase.
- Avoid unbounded user input directly in key names.
- Use `DeleteMany` for coordinated invalidation of known key sets.
- Bump key version when changing serialized payload semantics.

## Shaping Rollout

Compression, value limits, and encryption are enforced by every driver. A reader configured with
shaping can still read unmarked values written by older versions. The reverse is not true: older
optional-driver binaries cannot decode new `CMP1` or `ENC1` values because those drivers previously
ignored the shared shaping fields.

For an optional backend, upgrade every process that reads the cache before allowing upgraded
processes to write shaped values. A coordinated deployment or a temporary write pause is required.
When both features are enabled, the persisted order is `CMP1(ENC1(plaintext))`; changing the order
would make existing combined envelopes unreadable.

Treat encryption-key changes as a data migration. Flush the cache or keep the previous key available
until every value encrypted with it has expired; a wrong key fails closed with `ErrDecryptFailed`.

## Payload Size Limits

Set `cachecore.BaseConfig.MaxValueBytes` to enforce an application-level value limit. It is available through root `StoreConfig` and optional driver configs. The limit checks values entering the compression wrapper, which already include encryption overhead when encryption is enabled. It also checks stored bytes and bounds read-time decompression. A value can still exceed a backend limit because of its key, metadata, or driver encoding.

| Driver | Effective limit |
| :--- | :--- |
| Null | Values are discarded. |
| Memory | Available process memory. |
| File | Available disk space and filesystem limits. |
| Redis | Server limits for string values and available memory. |
| NATS | Server and JetStream limits, including the cache value envelope in per-key TTL mode. |
| Memcached | Approximately 1 MiB per item by default, configurable on the server with `-I`. |
| DynamoDB | 400 KB per item, including the key and other attributes. |
| SQLite, PostgreSQL, and MySQL | Blob, row, and packet limits vary by database engine and configuration. |

## TTL And Expiration Strategy

- Use shorter TTLs for frequently changing data.
- Use longer TTLs for stable reference data.
- Prefer explicit operation TTL for critical paths; fallback to default TTL for convenience APIs.

For precise operation semantics, see [Behavior Semantics](behavior-semantics.md).

## Miss-Storm Mitigation

Use layered mitigation rather than a single technique:

- Read-through helpers (`Remember*`) for lazy fill.
- Stale fallback (`RememberStale*`) for degraded upstream periods.
- Refresh-ahead (`RefreshAhead*`) for hot keys near expiry.
- Locking (`TryLock` / `Lock`) around expensive recomputation where needed.

### TTL Jitter Pattern

Add small random jitter to spread expirations for similarly written keys:

```go
base := 5 * time.Minute
jitter := time.Duration(rand.Int63n(int64(30 * time.Second)))
ttl := base + jitter
_ = c.Set(ctx, "catalog:item:42", payload, ttl)
```

Guideline:

- Keep jitter bounded (for example 5-15% of base TTL).
- Use the same jitter strategy for batch writes of related keys.

## Rate Limiting Guidance

- Current helpers use fixed-window counters.
- On shared backends, counters are shared across instances.
- On local backends (for example memory), counters are process-local.

For client-facing APIs:

- Use `RateLimit` for header-friendly metadata:
  - `remaining`
  - `resetAt`

## Locking Guidance

- Use short TTL locks for idempotent jobs and cache rebuild gates.
- Standard bundled backends validate an opaque owner token atomically before release, preventing an expired owner from deleting its successor's lock.
- Always design critical work to finish within lock TTL; expiration can still admit another owner while the original work runs.
- Locks do not renew automatically and do not provide fencing tokens, so keep protected work idempotent.
- Direct Cache helpers keep one local lifecycle per key until `Unlock`; use one `LockHandle` per independent operation when ownership may overlap.
- Custom Redis clients must support `Eval` before locking can safely acquire a key.
- Use a shared backend rather than memory or file when coordination must cross process boundaries.

## Observability Patterns

Attach an observer to capture hit/miss/error/latency by operation and driver:

```go
type Observer interface {
	OnCacheOp(ctx context.Context, event cache.CacheOpEvent)
}
```

Practical metrics pattern (Prometheus/OpenTelemetry):

```go
c = c.WithObserver(cache.ObserverFunc(func(ctx context.Context, event cache.CacheOpEvent) {
	_ = ctx
	_ = event.Key // do not use raw keys as metric labels (high cardinality)

	status := "ok"
	if event.Err != nil {
		status = "error"
	}

	// cache_operations_total{op,driver,status}
	// cache_duration_seconds{op,driver}
	// cache_reads_total{op,driver,result="hit|miss"} for read-ish ops

	if event.Operation == "get" || event.Operation == "get_json" || event.Operation == "get_string" || event.Operation == "remember" || event.Operation == "remember_stale" || event.Operation == "refresh_ahead" {
		result := "miss"
		if event.Hit {
			result = "hit"
		}
		_ = result
	}

	_ = status
	_ = event.Duration
	_ = event.Driver
}))
```

Recommended metrics:

- hit ratio by operation (`get`, `remember`, `remember_stale`, `refresh_ahead`)
- latency percentiles by driver and op
- error counts by op/driver
- lock contention and timeout counts
- rate-limit allowed vs denied counts

Recommended logging:

- sample slow operations
- include op, key namespace (not full sensitive key), driver, duration, error

## Rollout Checklist

- Validate with integration tests for selected production drivers (from the `integration` module):
  - `cd integration && INTEGRATION_DRIVER=all go test -tags=integration ./all`
- Run with race detector in CI for contention-sensitive paths.
- Load test hot-key behavior (`Remember*`, `RefreshAhead*`, locks).
- Monitor hit ratio and upstream dependency load before/after rollout.
