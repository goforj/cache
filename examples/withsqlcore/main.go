//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"os"

	"goforj.dev/cache/driver/sqlcore"
	_ "modernc.org/sqlite"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: advanced shared SQL core config (sqlite shown).
	store, err := sqlcore.New(sqlcore.Config{
		DriverName: "sqlite",
		DSN:        "file::memory:?cache=shared",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(store.Driver()) // sql
}
