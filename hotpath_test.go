package cache

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"goforj.dev/cache/cachecore"
)

// BenchmarkLayers compares equivalent operations at different call boundaries.
func BenchmarkLayers(b *testing.B) {
	ctx := context.Background()
	s := NewMemoryStore(ctx)
	c := NewCache(s)
	observed := NewCache(s).WithObserver(ObserverFunc(func(context.Context, CacheOpEvent) {}))
	key := "accounts:settings:us:profile:104287"
	val := make([]byte, 256)
	if err := s.Set(ctx, key, val, time.Hour); err != nil {
		b.Fatal(err)
	}
	keys := make([]string, 100)
	for i := range keys {
		keys[i] = fmt.Sprint(i)
		s.Set(ctx, keys[i], val, time.Hour)
	}
	for _, op := range []string{"raw", "public", "observed", "rawmiss", "miss", "remember", "stale", "addhit", "counter", "batch100"} {
		b.Run(op, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				switch op {
				case "raw":
					s.Get(ctx, key)
				case "public":
					c.GetBytes(ctx, key)
				case "observed":
					observed.GetBytes(ctx, key)
				case "rawmiss":
					s.Get(ctx, "no")
				case "miss":
					c.GetBytes(ctx, "no")
				case "remember":
					c.RememberBytes(ctx, key, time.Hour, nil)
				case "stale":
					c.RememberStaleBytes(ctx, key, time.Hour, time.Hour, nil)
				case "addhit":
					s.Add(ctx, key, val, time.Hour)
				case "counter":
					s.Increment(ctx, "ctr", 1, time.Hour)
				case "batch100":
					c.BatchGetBytes(ctx, keys...)
				}
			}
		})
	}
	for _, op := range []string{"read", "count"} {
		b.Run("parallel"+op, func(b *testing.B) {
			var id atomic.Int64
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				k := fmt.Sprint("counter", id.Add(1))
				for pb.Next() {
					if op == "read" {
						c.GetBytes(ctx, key)
					} else {
						s.Increment(ctx, k, 1, time.Hour)
					}
				}
			})
		})
	}
}

// BenchmarkInspector compares short pages of large namespaces.
func BenchmarkInspector(b *testing.B) {
	ctx := context.Background()
	for _, name := range []string{"memory", "file"} {
		b.Run(name, func(b *testing.B) {
			s := NewMemoryStore(ctx)
			n := 10000
			if name == "file" {
				s = NewFileStore(ctx, b.TempDir())
				n = 500
			}
			v := make([]byte, 4096)
			for i := range n {
				if err := s.Set(ctx, fmt.Sprintf("item%05d", i), v, time.Hour); err != nil {
					b.Fatal(err)
				}
			}
			for _, q := range []string{"", "item000"} {
				b.Run("query"+q, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						p, err := s.(cachecore.Inspector).ListPage(ctx, cachecore.ListPageOptions{Limit: 50, Query: q})
						if err != nil || len(p.Entries) != 50 {
							b.Fatal(err, len(p.Entries))
						}
					}
				})
			}
		})
	}
}
