package main

import (
	"fmt"
	"goforj.dev/cache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Inspector returns the optional browsing interface for the underlying store.

	// Example: detect inspector support
	c := cache.NewMemory()
	inspector, ok := c.Inspector()
	fmt.Println(ok, inspector.Capabilities().CanList) // true true
}
