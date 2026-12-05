package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// GetBytes returns raw bytes for key when present.

	// Example: get bytes
	ctx := context.Background()
	s := cache.NewMemoryStore(ctx)
	c := cache.NewCache(s)
	_ = c.SetBytes(ctx, "user:42", []byte("Ada"), 0)
	value, ok, _ := c.GetBytes(ctx, "user:42")
	fmt.Println(ok, string(value)) // true Ada
}
