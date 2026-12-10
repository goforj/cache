//go:build ignore
// +build ignore

package main

import (
	"fmt"
	"github.com/redis/go-redis/v9"
	"goforj.dev/cache/driver/rediscache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: explicit Redis driver config.
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	store := rediscache.New(rediscache.Config{Client: rdb})
	fmt.Println(store.Driver()) // redis
}
