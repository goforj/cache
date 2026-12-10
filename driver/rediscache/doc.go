// Package rediscache provides a Redis-backed cache.Store implementation.
//
// Example:
//
//	import (
//		"goforj.dev/cache"
//		"goforj.dev/cache/driver/rediscache"
//	)
//
//	store := rediscache.New(rediscache.Config{
//		Addr:   "127.0.0.1:6379",
//		Prefix: "app",
//	})
//	c := cache.NewCache(store)
package rediscache
