package main

import (
	"context"
	"github.com/goforj/cache/cachefake"
	"testing"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// AssertCalled verifies key was touched by op the expected number of times.

	f := cachefake.New()
	c := f.Cache()
	_ = c.SetString(context.Background(), "settings:mode", "dark", 0)
	t := &testing.T{}
	f.AssertCalled(t, cachefake.OpSet, "settings:mode", 1)
}
