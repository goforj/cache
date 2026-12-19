// Package cachefake_test checks fake-time support through the public API.
package cachefake_test

import (
	"testing"
	"testing/synctest"
	"time"

	"goforj.dev/cache/cachefake"
)

// TestFakeExpiry checks that expiration requires no wall time or background cleanup.
func TestFakeExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := cachefake.New()
		c := f.Cache()
		if err := c.SetString(t.Context(), "key", "value", time.Hour); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(time.Hour - time.Nanosecond)
		if _, ok, err := c.GetString(t.Context(), "key"); err != nil || !ok {
			t.Fatal("expired early", err)
		}
		synctest.Sleep(2 * time.Nanosecond)
		if _, ok, err := c.GetString(t.Context(), "key"); err != nil || ok {
			t.Fatal("did not expire", err)
		}
	})
}

// TestExpiredHandleCannotReleaseSuccessor checks ownership across a virtual TTL boundary.
func TestExpiredHandleCannotReleaseSuccessor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := cachefake.New()
		c := f.Cache()
		ctx := t.Context()
		first := c.NewLockHandle("invoice", time.Minute)
		second := c.NewLockHandle("invoice", time.Minute)
		if ok, err := first.Acquire(ctx); err != nil || !ok {
			t.Fatal("first acquisition failed", err)
		}
		synctest.Sleep(2 * time.Minute)
		if ok, err := second.Acquire(ctx); err != nil || !ok {
			t.Fatal("successor could not acquire expired lock", err)
		}
		if err := first.Release(ctx); err != nil {
			t.Fatal(err)
		}
		if ok, err := first.Acquire(ctx); err != nil || ok {
			t.Fatal("stale release removed the successor's lock", err)
		}
		if err := second.Release(ctx); err != nil {
			t.Fatal(err)
		}
		if ok, err := first.Acquire(ctx); err != nil || !ok {
			t.Fatal("lock remained after owner release", err)
		}
		f.AssertTotal(t, cachefake.OpAdd, 4)
		f.AssertTotal(t, cachefake.OpDelete, 2)
	})
}
