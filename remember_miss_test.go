package cache

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// TestConcurrentRemember verifies sharing is opt-in and decoded values belong to each caller.
func TestConcurrentRemember(t *testing.T) {
	base := NewMemory()
	for _, c := range []*Cache{base.WithCoalescing(), base} {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			gate := make(chan struct{})
			results := make(chan []int, 32)
			for range cap(results) {
				go func() {
					v, err := c.Remember[[]int](t.Context(), "profile", time.Hour, func() ([]int, error) {
						calls.Add(1)
						<-gate
						return []int{42}, nil
					})
					if err != nil {
						t.Error(err)
					}
					results <- v
				}()
			}
			synctest.Wait()
			want := int32(cap(results))
			if c != base {
				want = 1
			}
			if calls.Load() != want {
				t.Errorf("got %d loaders, want %d", calls.Load(), want)
			}
			close(gate)
			for range cap(results) {
				v := <-results
				if len(v) != 1 || v[0] != 42 {
					t.Fatalf("result %v", v)
				}
				v[0] = 0
			}
			if err := c.Delete(t.Context(), "profile"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestSharedWait checks cancellation, stale isolation and independent response buffers.
func TestSharedWait(t *testing.T) {
	c := NewMemory().WithCoalescing()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		results := make(chan []byte, 2)
		load := func() ([]byte, error) { <-gate; return []byte("foo"), nil }
		for range 2 {
			go func() {
				v, err := c.RememberBytes(t.Context(), "a", time.Hour, load)
				if err != nil {
					t.Error(err)
				}
				results <- v
			}()
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := c.RememberBytes(ctx, "a", time.Hour, load); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if _, err := c.RememberBytes(ctx, "b", time.Hour, load); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		sentinel := errors.New("offline")
		_, _, err := c.RememberStaleBytes(t.Context(), "a", time.Hour, time.Hour, func() ([]byte, error) { return nil, sentinel })
		if !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
		close(gate)
		first := <-results
		first[0] = 'x'
		if string(<-results) != "foo" {
			t.Fatal("aliased buffers")
		}
	})
}

// TestLoaderExit ensures a failing leader releases all waiters and permits retries.
func TestLoaderExit(t *testing.T) {
	c := NewMemory().WithCoalescing()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		go func() {
			defer func() {
				if recover() != "stop" {
					t.Error("lost panic")
				}
			}()
			_, _ = c.RememberBytes(t.Context(), "a", time.Hour, func() ([]byte, error) { <-gate; panic("stop") })
		}()
		synctest.Wait()
		done := make(chan error, 1)
		go func() { _, err := c.RememberBytes(t.Context(), "a", time.Hour, nil); done <- err }()
		synctest.Wait()
		close(gate)
		if <-done == nil {
			t.Fatal("missing error")
		}
		fail := errors.New("retry")
		if _, err := c.Remember[int](t.Context(), "a", time.Hour, func() (int, error) { return 0, fail }); !errors.Is(err, fail) {
			t.Fatal(err)
		}
		if v, err := c.Remember[int](t.Context(), "a", time.Hour, func() (int, error) { return 42, nil }); err != nil || v != 42 {
			t.Fatal(v, err)
		}
	})
}

// TestSharedStaleFallback checks that waiters see the same fallback state as the loader.
func TestSharedStaleFallback(t *testing.T) {
	c := NewMemory().WithCoalescing()
	if err := c.SetBytes(t.Context(), "a"+staleSuffix, []byte("old"), time.Hour); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		var count atomic.Int32
		for range 8 {
			go func() {
				v, stale, err := c.RememberStaleBytes(t.Context(), "a", time.Minute, time.Hour, func() ([]byte, error) {
					count.Add(1)
					<-gate
					return nil, errors.New("offline")
				})
				if err != nil || !stale || string(v) != "old" {
					t.Error(v, stale, err)
				}
			}()
		}
		synctest.Wait()
		close(gate)
		synctest.Wait()
		if count.Load() != 1 {
			t.Fatal(count.Load())
		}
	})
}
