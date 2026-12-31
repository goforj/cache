package cache

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestMemoize checks type inference, key reuse and the loader's error boundary.
func TestMemoize(t *testing.T) {
	type user struct{ Name string }
	type id int
	store := NewMemory().WithCoalescing()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	missing := errors.New("missing")
	calls := 0
	users := store.Memoize(func(n id) string { return fmt.Sprintf("users:%d", n) }, time.Minute, func(got context.Context, n id) (user, error) {
		calls++
		if got != ctx {
			t.Fatal("lost caller context")
		}
		if n == 0 {
			return user{}, missing
		}
		return user{Name: "Ada"}, nil
	})
	for range 2 {
		if u, err := users.Load(ctx, 1); err != nil || u.Name != "Ada" {
			t.Fatal(u, err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	if u, hit, err := store.Get[user](ctx, "users:1"); err != nil || !hit || u.Name != "Ada" {
		t.Fatal(u, hit, err)
	}
	if err := users.Forget(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := users.Load(ctx, 1); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
	for range 2 {
		if _, err := users.Load(ctx, 0); !errors.Is(err, missing) {
			t.Fatal(err)
		}
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}
