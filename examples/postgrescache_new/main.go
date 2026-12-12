package main

import (
	"fmt"
	"goforj.dev/cache/driver/postgrescache"
	"os"
)

// run demonstrates New.
func run() error {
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
		return err
	}
	fmt.Println(store.Driver()) // sql
	return nil
}

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
