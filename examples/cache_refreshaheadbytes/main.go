package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
	"time"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// RefreshAheadBytes returns cached value immediately and refreshes asynchronously when near expiry.
	// On miss, it computes and stores synchronously.

	// Example: refresh ahead
	ctx := context.Background()
	c := cache.NewCache(cache.NewMemoryStore(ctx))
	body, err := c.RefreshAheadBytes(ctx, "dashboard:summary", time.Minute, 10*time.Second, func() ([]byte, error) {
		return []byte("payload"), nil
	})
	fmt.Println(err == nil, len(body) > 0) // true true
}
