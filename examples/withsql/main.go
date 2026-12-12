//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"os"

	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/sqlitecache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: sqlite via explicit driver config.
	store, err := sqlitecache.New(sqlitecache.Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "svc"},
		DSN:        "file::memory:?cache=shared",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // sql
}
