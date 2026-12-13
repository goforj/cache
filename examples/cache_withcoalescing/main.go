package main

import (
	"context"
	"fmt"
	"goforj.dev/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// WithCoalescing returns a copy that shares concurrent Remember misses within this process.
	// Reuse the returned cache. The first caller supplies the loader, context and TTL.
	// Other callers can cancel their own wait. Use the same codec for a key and never
	// request the same key recursively from its loader. Stale loads form a separate group.

	// Example: share concurrent cache misses
	c := cache.NewMemory().WithCoalescing()
	name, err := c.Remember[string](context.Background(), "user:42", time.Minute, func() (string, error) {
		return "Ada", nil
	})
	fmt.Println(name, err)
	// Ada <nil>
}
