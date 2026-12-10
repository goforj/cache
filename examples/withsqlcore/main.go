//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"time"

	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/sqlcore"
	_ "modernc.org/sqlite"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: advanced shared SQL core config (sqlite shown).
	store, err := sqlcore.New(sqlcore.Config{
		BaseConfig: cachecore.BaseConfig{
			DefaultTTL: 5 * time.Minute,
			Prefix:     "app",
		},
		DriverName: "sqlite",
		DSN:        "file::memory:?cache=shared",
		Table:      "cache_entries",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(store.Driver()) // sql
}
