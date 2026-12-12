package main

import (
	"context"
	"fmt"
	"goforj.dev/cache/driver/dynamocache"
	"os"
)

// run demonstrates New.
func run() error {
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
		return err
	}
	fmt.Println(store.Driver()) // dynamodb
	return nil
}

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
