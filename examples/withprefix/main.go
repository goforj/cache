//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/rediscache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: prefix keys via explicit Redis config.
	store := rediscache.New(rediscache.Config{
		BaseConfig: cachecore.BaseConfig{Prefix: "svc"},
	})
	fmt.Println(store.Driver()) // redis
}
