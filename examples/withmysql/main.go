//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"os"

	"goforj.dev/cache/driver/mysqlcache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: mysql via explicit driver config.
	store, err := mysqlcache.New(mysqlcache.Config{
		DSN: "user:pass@tcp(127.0.0.1:3306)/app?parseTime=true",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // sql
}
