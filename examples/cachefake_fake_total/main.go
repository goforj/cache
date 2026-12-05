package main

import (
	"context"
	"github.com/goforj/cache/cachefake"
)

// main keeps this generated example executable so API drift fails during compilation.
func main() {
	// Total returns total calls for an op across keys.

	f := cachefake.New()
	c := f.Cache()
	_ = c.Delete(context.Background(), "a")
	_ = c.Delete(context.Background(), "b")
	n := f.Total(cachefake.OpDelete)
	_ = n
}
