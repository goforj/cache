package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"goforj.dev/cache"
)

// main shows that a second lookup reuses the first price.
func main() {
	ctx := context.Background()
	c := cache.NewMemory()
	loads := 0
	loadPrice := func() (int, error) {
		loads++
		return 4900, nil
	}

	for range 2 {
		price, err := c.Remember(ctx, "product:42:price", time.Minute, loadPrice)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Price: %d cents, loads: %d\n", price, loads)
		// Output: Price: 4900 cents, loads: 1
		// Output: Price: 4900 cents, loads: 1
	}
}
