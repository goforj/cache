package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// NewLockHandle creates a reusable lock handle for a key/ttl pair.

	// Example: lock handle acquire/release
	ctx := context.Background()
	c := cache.NewCache(cache.NewMemoryStore(ctx))
	lock := c.NewLockHandle("job:sync", 10*time.Second)
	locked, err := lock.Acquire(ctx)
	fmt.Println(err == nil, locked) // true true
	if locked {
		_ = lock.Release(ctx)
	}
}
