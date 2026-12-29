package cache

import (
	"math"
	"strconv"
	"testing"
	"time"

	"goforj.dev/cache/cachecore"
)

func TestCounterBounds(t *testing.T) {
	ctx := t.Context()
	for name, store := range map[string]cachecore.Store{"memory": NewMemoryStore(ctx), "file": newTempFileStore(t)} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name               string
				initial, delta     int64
				subtract, overflow bool
				want               int64
			}{
				{"increment overflow", math.MaxInt64, 1, false, true, 0},
				{"negative increment", math.MinInt64, -1, false, true, 0},
				{"decrement underflow", math.MinInt64, 1, true, true, 0},
				{"negative decrement", math.MaxInt64, -1, true, true, 0},
				{"subtract minimum", -1, math.MinInt64, true, false, math.MaxInt64},
				{"add minimum", 0, math.MinInt64, false, false, math.MinInt64},
			} {
				t.Run(tc.name, func(t *testing.T) {
					const key = "counter"
					if err := store.Set(ctx, key, []byte(strconv.FormatInt(tc.initial, 10)), time.Hour); err != nil {
						t.Fatal(err)
					}
					update := store.Increment
					if tc.subtract {
						update = store.Decrement
					}
					got, err := update(ctx, key, tc.delta, time.Minute)
					want := tc.want
					if tc.overflow {
						if err == nil {
							t.Errorf("expected overflow error, got %d", got)
						}
						want = tc.initial
					} else if err != nil || got != want {
						t.Fatalf("update = %d, %v; want %d", got, err, want)
					}
					if data, ok, err := store.Get(ctx, key); err != nil || !ok || string(data) != strconv.FormatInt(want, 10) {
						t.Errorf("stored %q, %v, %v; want %d", data, ok, err, want)
					}
				})
			}
			if _, err := store.Decrement(ctx, "missing", math.MinInt64, 0); err == nil {
				t.Error("expected overflow for missing key")
			}
			if _, ok, err := store.Get(ctx, "missing"); ok || err != nil {
				t.Errorf("expected missing key, got ok=%v, err=%v", ok, err)
			}
		})
	}
}
