//go:build ignore
// +build ignore

package main

import (
	"context"
	"fmt"
	"goforj.dev/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Acquire attempts to acquire the lock once (non-blocking).

	// Example: single acquire attempt
	ctx := context.Background()
	c := cache.NewCache(cache.NewMemoryStore(ctx))
	lock := c.NewLockHandle("job:sync", 10*time.Second)
	locked, err := lock.Acquire(ctx)
	fmt.Println(err == nil, locked) // true true
}
