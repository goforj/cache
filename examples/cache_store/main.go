package main

import (
	"fmt"
	"goforj.dev/cache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Store returns the underlying store implementation.

	// Example: access store
	c := cache.NewMemory()
	fmt.Println(c.Store().Driver()) // memory
}
