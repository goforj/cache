package main

import (
	"fmt"
	"goforj.dev/cache/driver/postgrescache"
	"os"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// New builds a postgres-backed cachecore.Store using the pgx stdlib driver.
	//
	// Defaults:
	// - DefaultTTL: 5*time.Minute when zero
	// - Prefix: "app" when empty
	// - Table: "cache_entries" when empty
	// - DSN: required

	// Example: postgres via explicit driver config
	store, err := postgrescache.New(postgrescache.Config{
		DSN: "postgres://user:pass@localhost:5432/app?sslmode=disable",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(store.Driver()) // sql
}
