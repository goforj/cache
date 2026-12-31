package cache

import (
	"context"
	"time"
)

// Lookup binds reads and invalidations to one key function.
type Lookup[K, V any] struct {
	store *Cache
	key   func(K) string
	ttl   time.Duration
	load  func(context.Context, K) (V, error)
}

// Memoize binds a loader to a key function and a lifetime. Include every
// input that affects the result (such as a tenant ID) in the key. Values use
// the same codec and optional coalescing as Remember.
// @group Read Through
//
// Example: load a profile twice and invalidate it
//
//	ctx := context.Background()
//	store := cache.NewMemory()
//	key := func(id int) string { return fmt.Sprintf("user:%d", id) }
//	calls := 0
//	users := store.Memoize(key, time.Minute, func(ctx context.Context, id int) (string, error) {
//		calls++
//		return "Alice", nil
//	})
//	for range 2 {
//		name, err := users.Load(ctx, 42)
//		if err != nil {
//			panic(err)
//		}
//		fmt.Println(name, calls)
//		// Alice 1
//		// Alice 1
//	}
//	if err := users.Forget(ctx, 42); err != nil {
//		panic(err)
//	}
//	name, err := users.Load(ctx, 42)
//	if err != nil {
//		panic(err)
//	}
//	fmt.Println(name, calls)
//	// Alice 2
func (c *Cache) Memoize[K, V any](key func(K) string, ttl time.Duration, load func(context.Context, K) (V, error)) Lookup[K, V] {
	return Lookup[K, V]{store: c, key: key, ttl: ttl, load: load}
}

// Load returns the cached value or calls the loader on a miss. Loader errors are not cached.
// @group Read Through
func (l Lookup[K, V]) Load(ctx context.Context, id K) (V, error) {
	return l.store.Remember(ctx, l.key(id), l.ttl, func() (V, error) { return l.load(ctx, id) })
}

// Forget deletes the cached value. It does not cancel an in-flight load.
// @group Invalidation
func (l Lookup[K, V]) Forget(ctx context.Context, id K) error { return l.store.Delete(ctx, l.key(id)) }
