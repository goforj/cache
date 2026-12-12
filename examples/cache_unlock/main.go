package main

import (
	"context"
	"goforj.dev/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Unlock closes this Cache instance's lifecycle and releases the key only while it still owns the backend lock.

	// Example: unlock key
	ctx := context.Background()
	c := cache.NewMemory()
	locked, _ := c.TryLock(ctx, "job:sync", 10*time.Second)
	if locked {
		_ = c.Unlock(ctx, "job:sync")
	}
}
