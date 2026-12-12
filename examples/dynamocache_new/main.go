package main

import (
	"context"
	"fmt"
	"goforj.dev/cache/driver/dynamocache"
	"os"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// New builds a DynamoDB-backed cachecore.Store.
	//
	// Defaults:
	// - Region: "us-east-1" when empty
	// - Table: "cache_entries" when empty
	// - DefaultTTL: 5*time.Minute when zero
	// - Prefix: "app" when empty
	// - Client: auto-created when nil (uses Region and optional Endpoint)
	// - Endpoint: empty by default (normal AWS endpoint resolution)

	// Example: use a custom DynamoDB table
	ctx := context.Background()
	store, err := dynamocache.New(ctx, dynamocache.Config{
		Table: "sessions",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(store.Driver()) // dynamodb
}
