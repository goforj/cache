//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"os"

	"goforj.dev/cache/driver/postgrescache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: postgres via explicit driver config.
	store, err := postgrescache.New(postgrescache.Config{
		DSN: "postgres://user:pass@localhost:5432/app?sslmode=disable",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // sql
}
