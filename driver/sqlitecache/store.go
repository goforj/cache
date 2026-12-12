package sqlitecache

import (
	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/sqlcore"
	_ "modernc.org/sqlite"
)

// Config configures a sqlite-backed cache store.
type Config struct {
	cachecore.BaseConfig
	DSN   string
	Table string
}

// New builds a sqlite-backed cachecore.Store.
//
// Defaults:
// - DefaultTTL: 5*time.Minute when zero
// - Prefix: "app" when empty
// - Table: "cache_entries" when empty
// - DSN: required
//
// Example: sqlite via explicit driver config
//
//	store, err := sqlitecache.New(sqlitecache.Config{
//		DSN: "file::memory:?cache=shared",
//	})
//	if err != nil {
//		fmt.Fprintln(os.Stderr, err)
//		return
//	}
//	fmt.Println(store.Driver()) // sql
func New(cfg Config) (cachecore.Store, error) {
	return sqlcore.New(sqlcore.Config{
		BaseConfig: cfg.BaseConfig,
		DriverName: "sqlite",
		DSN:        cfg.DSN,
		Table:      cfg.Table,
	})
}
