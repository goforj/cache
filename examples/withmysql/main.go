//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"time"

	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/mysqlcache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: mysql via explicit driver config.
	store, err := mysqlcache.New(mysqlcache.Config{
		BaseConfig: cachecore.BaseConfig{
			DefaultTTL: 5 * time.Minute,
			Prefix:     "app",
		},
		DSN:   "user:pass@tcp(127.0.0.1:3306)/app?parseTime=true",
		Table: "cache_entries",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(store.Driver()) // sql
}
