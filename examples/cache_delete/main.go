package main

import (
	"context"
	"fmt"
	"goforj.dev/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Delete removes a single key.

	// Example: delete key
	ctx := context.Background()
	c := cache.NewMemory()
	_ = c.SetBytes(ctx, "a", []byte("1"), time.Minute)
	fmt.Println(c.Delete(ctx, "a") == nil) // true
}
