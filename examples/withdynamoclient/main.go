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
	// Example: inject dynamo client via explicit driver config.
	ctx := context.Background()
	var client dynamocache.DynamoAPI // assume already configured
	store, err := dynamocache.New(ctx, dynamocache.Config{Client: client})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(store.Driver()) // dynamodb
}
