//go:build ignore
// +build ignore

package main

import (
	"context"
	"fmt"
	"github.com/gomodule/redigo/redis"
	"goforj.dev/cache/driver/rediscache"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Example: explicit Redis driver config.
	rdb := &redis.Pool{MaxIdle: 8, DialContext: func(ctx context.Context) (redis.Conn, error) { return redis.DialContext(ctx, "tcp", "127.0.0.1:6379") }}
	defer rdb.Close()
	store := rediscache.New(rediscache.Config{Client: rdb})
	fmt.Println(store.Driver()) // redis
}
