//go:build ignore
// +build ignore

package main

import (
	"context"
	"fmt"
	"os"

	"goforj.dev/cache/driver/dynamocache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: use a custom DynamoDB table.
	ctx := context.Background()
	store, err := dynamocache.New(ctx, dynamocache.Config{Table: "sessions"})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // dynamodb
}
