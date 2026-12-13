//go:build integration

package all

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/driver/rediscache"
)

// TestRedisOperations covers Lua integer precision and restricted users on a real Redis server.
func TestRedisOperations(t *testing.T) {
	if !integrationDriverEnabled("redis") && !integrationDriverEnabled("rediscache") {
		t.Skip("Redis not selected")
	}
	ctx := t.Context()
	container, addr := startRedisContainer(t, ctx)
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = container.Terminate(shutdown)
	}()
	admin, err := redis.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	store := rediscache.New(rediscache.Config{Addr: addr})
	for _, i := range []int64{1<<53 + 1, math.MaxInt64, math.MinInt64} {
		if err := store.Set(ctx, "x", []byte("0"), time.Hour); err != nil {
			t.Fatal(err)
		}
		got, err := store.Increment(ctx, "x", i, time.Minute)
		if got != i || err != nil {
			t.Fatalf("want %d got %d %v", i, got, err)
		}
		ttl, err := redis.Int(admin.Do("PTTL", "app:x"))
		if err != nil || ttl < 55000 || ttl > 60000 {
			t.Fatal(ttl, err)
		}
		if i == math.MaxInt64 {
			if _, err := store.Increment(ctx, "x", 1, time.Hour); err == nil {
				t.Fatal("overflow accepted")
			}
			if ttl, err := redis.Int(admin.Do("PTTL", "app:x")); err != nil || ttl > 60000 || ttl <= 0 {
				t.Fatalf("overflow changed TTL: %d %v", ttl, err)
			}
		}
	}
	for _, tc := range []struct{ name, deny string }{
		{"noscript", "-eval"}, {"noread", "-get"}, {"noexpiry", "-pexpire"}, {"nosize", "-strlen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := admin.Do("ACL", "SETUSER", tc.name, "on", ">test", "~app:*", "+@all", tc.deny); err != nil {
				t.Fatal(err)
			}
			s := rediscache.New(rediscache.Config{Addr: addr, Username: tc.name, Password: "test"})
			got, err := s.Increment(ctx, tc.name, 3, time.Minute)
			if tc.name == "noexpiry" {
				if err == nil {
					t.Fatal("expected expiry denial")
				}
				if exists, err := redis.Bool(admin.Do("EXISTS", "app:"+tc.name)); exists || err != nil {
					t.Fatalf("denied increment persisted: %v %v", exists, err)
				}
				return
			}
			if got != 3 || err != nil {
				t.Fatalf("increment returned %d %v", got, err)
			}
			if ttl, err := redis.Int(admin.Do("PTTL", "app:"+tc.name)); err != nil || ttl <= 0 {
				t.Fatalf("missing TTL: %d %v", ttl, err)
			}
			if tc.name == "nosize" {
				page, err := s.(cachecore.Inspector).ListPage(ctx, cachecore.ListPageOptions{Query: tc.name})
				if err != nil || len(page.Entries) != 1 || page.Entries[0].SizeBytes != 1 {
					t.Fatalf("GET fallback: %+v %v", page, err)
				}
			}
		})
	}
}
