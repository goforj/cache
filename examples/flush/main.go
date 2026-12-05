//go:build ignore
// +build ignore

package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Flush clears all keys for this store scope.

	// Example: flush all keys
	ctx := context.Background()
	c := cache.NewCache(cache.NewMemoryStore(ctx))
	_ = c.SetBytes(ctx, "a", []byte("1"), time.Minute)
	fmt.Println(c.Flush(ctx) == nil) // true
}
