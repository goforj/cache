package main

import (
	"context"
	"fmt"
	"goforj.dev/cache"
	"goforj.dev/cache/cachecore"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// NewNullStoreWithConfig builds a null store with shared wrappers (compression/encryption/limits).

	// Example: null helper with shared wrappers enabled
	ctx := context.Background()
	store := cache.NewNullStoreWithConfig(ctx, cache.StoreConfig{
		BaseConfig: cachecore.BaseConfig{
			Compression:   cache.CompressionGzip,
			MaxValueBytes: 1024,
		},
	})
	fmt.Println(store.Driver()) // null
}
