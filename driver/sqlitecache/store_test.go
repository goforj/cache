package sqlitecache

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/cachetest"
)

// TestSQLiteStoreContract applies the reusable store contract to an in-memory SQLite database.
func TestSQLiteStoreContract(t *testing.T) {
	store, err := New(Config{
		BaseConfig: cachecore.BaseConfig{DefaultTTL: time.Second, Prefix: "contract"},
		DSN:        "file::memory:?cache=shared",
		Table:      "cache_entries",
	})
	if err != nil {
		t.Fatalf("sqlite store create failed: %v", err)
	}

	cachetest.RunStoreContract(t, store, cachetest.Options{
		CaseName: t.Name(),
		TTL:      50 * time.Millisecond,
		TTLWait:  120 * time.Millisecond,
	})
}

// TestSQLiteStoreAppliesShapingConfiguration verifies wrapper configs forward every BaseConfig field.
func TestSQLiteStoreAppliesShapingConfiguration(t *testing.T) {
	store, err := New(Config{
		BaseConfig: cachecore.BaseConfig{
			Compression:   cachecore.CompressionGzip,
			EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
		},
		DSN:   "file::memory:?cache=shared",
		Table: "cache_shaping",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if err := store.Set(ctx, "secret", []byte("payload"), time.Minute); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := store.Get(ctx, "secret")
	if err != nil || !ok || string(got) != "payload" {
		t.Fatalf("shaped round trip: got=%q ok=%v err=%v", got, ok, err)
	}
}

// BenchmarkSQLitePage measures the cost of decoding entire payloads for size metadata.
func BenchmarkSQLitePage(b *testing.B) {
	s, e := New(Config{DSN: "file:sqlbench?mode=memory&cache=shared"})
	if e != nil {
		b.Fatal(e)
	}
	defer s.(io.Closer).Close()
	v := make([]byte, 4096)
	for i := range 1000 {
		if e := s.Set(b.Context(), fmt.Sprint(i), v, time.Hour); e != nil {
			b.Fatal(e)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		page, e := s.(cachecore.Inspector).ListPage(b.Context(), cachecore.ListPageOptions{Limit: 50})
		if e != nil || len(page.Entries) != 50 || page.Entries[0].SizeBytes != 4096 {
			b.Fatal(e)
		}
	}
}
