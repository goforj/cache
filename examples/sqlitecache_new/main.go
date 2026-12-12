package main

import (
	"fmt"
	"goforj.dev/cache/driver/sqlitecache"
	"os"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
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
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(store.Driver()) // sql
}
