package rediscache

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"goforj.dev/cache/cachecore"
)

// benchmarkStore keeps benchmark keys isolated from previous runs on a disposable Redis server.
func benchmarkStore(b *testing.B) cachecore.Store {
	b.Helper()
	addr := os.Getenv("REDIS_BENCH_ADDR")
	if addr == "" {
		b.Skip("set REDIS_BENCH_ADDR to a disposable Redis server")
	}
	s := New(Config{Addr: addr, BaseConfig: cachecore.BaseConfig{Prefix: fmt.Sprintf("bench:%d", time.Now().UnixNano())}})
	b.Cleanup(func() {
		if err := s.Flush(context.Background()); err != nil {
			b.Error(err)
		}
	})
	return s
}

// BenchmarkRedisCommands separates cancellation overhead from the command and pool costs.
func BenchmarkRedisCommands(b *testing.B) {
	s := benchmarkStore(b)
	data := bytes.Repeat([]byte("a"), 256)
	if err := s.Set(b.Context(), "value", data, time.Hour); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"background", "cancellable"} {
		ctx := context.Background()
		if mode == "cancellable" {
			ctx = b.Context()
		}
		for _, op := range []string{"Get", "Set", "Increment"} {
			b.Run(mode+"/"+op, func(b *testing.B) {
				b.ReportAllocs()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						var err error
						switch op {
						case "Get":
							var ok bool
							_, ok, err = s.Get(ctx, "value")
							if err == nil && !ok {
								b.Error("unexpected miss")
								return
							}
						case "Set":
							err = s.Set(ctx, "value", data, time.Hour)
						case "Increment":
							_, err = s.Increment(ctx, "count", 1, time.Hour)
						}
						if err != nil {
							b.Error(err)
							return
						}
					}
				})
			})
		}
	}
}

// BenchmarkRedisDeleteMany measures argument construction without timing fixture creation.
func BenchmarkRedisDeleteMany(b *testing.B) {
	s := benchmarkStore(b)
	for _, n := range []int{1, 100} {
		keys := make([]string, n)
		for i := range keys {
			keys[i] = fmt.Sprintf("unused%d", i)
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := s.DeleteMany(b.Context(), keys...); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRedisListPage measures the first 50 entries across 1,000 four-KiB values.
func BenchmarkRedisListPage(b *testing.B) {
	s := benchmarkStore(b)
	inspect := s.(cachecore.Inspector)
	v := bytes.Repeat([]byte("a"), 4096)
	for i := range 1000 {
		if err := s.Set(b.Context(), fmt.Sprintf("key%04d", i), v, time.Hour); err != nil {
			b.Fatal(err)
		}
	}
	for _, query := range []string{"", "key07"} {
		b.Run("query="+query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r, err := inspect.ListPage(b.Context(), cachecore.ListPageOptions{Limit: 50, Query: query})
				if err != nil || len(r.Entries) != 50 || !r.HasMore || r.Entries[0].SizeBytes != len(v) {
					b.Fatal(err, r.HasMore, len(r.Entries))
				}
			}
		})
	}
}
