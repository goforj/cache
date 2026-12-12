package main

import (
	"fmt"
	"goforj.dev/cache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// NewMemory creates an isolated in-process cache with the default settings.
	// Use NewMemoryStoreWithConfig and NewCache to customize the store.

	// Example: in-memory cache
	c := cache.NewMemory()
	fmt.Println(c.Driver())
	// memory
}
