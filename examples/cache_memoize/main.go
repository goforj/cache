package main

import (
	"context"
	"fmt"
	"goforj.dev/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Memoize binds a loader to a key function and a lifetime. Include every
	// input that affects the result (such as a tenant ID) in the key. Values use
	// the same codec and optional coalescing as Remember.

	// Example: load a profile twice and invalidate it
	ctx := context.Background()
	store := cache.NewMemory()
	key := func(id int) string { return fmt.Sprintf("user:%d", id) }
	calls := 0
	users := store.Memoize(key, time.Minute, func(ctx context.Context, id int) (string, error) {
		calls++
		return "Alice", nil
	})
	for range 2 {
		name, err := users.Load(ctx, 42)
		if err != nil {
			panic(err)
		}
		fmt.Println(name, calls)
		// Alice 1
		// Alice 1
	}
	if err := users.Forget(ctx, 42); err != nil {
		panic(err)
	}
	name, err := users.Load(ctx, 42)
	if err != nil {
		panic(err)
	}
	fmt.Println(name, calls)
	// Alice 2
}
