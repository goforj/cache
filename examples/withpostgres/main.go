//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"time"

	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/postgrescache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: postgres via explicit driver config.
	store, err := postgrescache.New(postgrescache.Config{
		BaseConfig: cachecore.BaseConfig{
			DefaultTTL: 5 * time.Minute,
			Prefix:     "app",
		},
		DSN:   "postgres://user:pass@localhost:5432/app?sslmode=disable",
		Table: "cache_entries",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(store.Driver()) // sql
}
