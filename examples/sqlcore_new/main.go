package main

import (
	"fmt"
	"goforj.dev/cache/driver/sqlcore"
	_ "modernc.org/sqlite"
	"os"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// New opens a SQL-backed cache store and initializes its schema. The caller owns
	// the store and can release its database pool through io.Closer.
	//
	// Defaults:
	// - Table: "cache_entries" when empty
	// - DefaultTTL: 5*time.Minute when zero
	// - Prefix: "app" when empty
	// - DriverName: required
	// - DSN: required

	// Example: advanced shared SQL core config
	store, err := sqlcore.New(sqlcore.Config{
		DriverName: "sqlite",
		DSN:        "file::memory:?cache=shared",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(store.Driver()) // sql
}
