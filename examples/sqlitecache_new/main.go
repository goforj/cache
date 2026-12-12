package main

import (
	"fmt"
	"goforj.dev/cache/driver/sqlitecache"
	"os"
)

// run demonstrates New.
func run() error {
	// New builds a sqlite-backed cachecore.Store.
	//
	// Defaults:
	// - DefaultTTL: 5*time.Minute when zero
	// - Prefix: "app" when empty
	// - Table: "cache_entries" when empty
	// - DSN: required

	// Example: sqlite via explicit driver config
	store, err := sqlitecache.New(sqlitecache.Config{
		DSN: "file::memory:?cache=shared",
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
