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
	// Example: Dynamo local endpoint via explicit driver config.
	ctx := context.Background()
	store, err := dynamocache.New(ctx, dynamocache.Config{Endpoint: "http://localhost:8000"})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // dynamodb
}
