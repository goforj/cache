package main

import (
	"fmt"
	"goforj.dev/cache/driver/mysqlcache"
	"os"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// New builds a mysql-backed cachecore.Store.
	//
	// Defaults:
	// - DefaultTTL: 5*time.Minute when zero
	// - Prefix: "app" when empty
	// - Table: "cache_entries" when empty
	// - DSN: required

	// Example: mysql via explicit driver config
	store, err := mysqlcache.New(mysqlcache.Config{
		DSN: "user:pass@tcp(127.0.0.1:3306)/app?parseTime=true",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(store.Driver()) // sql
}
