package memory

import (
	"context"
	"math"
	"testing"
	"time"

	"goforj.dev/cache/cachecore"
)

// TestMemoryStoreReadInt64Variants verifies numeric decoding distinguishes misses, values, and malformed data.
func TestMemoryStoreReadInt64Variants(t *testing.T) {
	ms := New(DefaultTTL, 0)

	ms.cache.Set("nonbytes", "string", time.Minute)
	if _, ok, err := ms.Get(context.Background(), "nonbytes"); err != nil {
		t.Fatalf("get failed: %v", err)
	} else if ok {
		t.Fatalf("expected ok=false for non-byte payload")
	}

	ms.cache.Set("string", "7", time.Minute)
	if val, ok, err := ms.readInt64("string"); err != nil || !ok || val != 7 {
		t.Fatalf("string parse failed: val=%d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("uint", uint64(math.MaxInt64)+1, time.Minute)
	if _, _, err := ms.readInt64("uint"); err == nil {
		t.Fatalf("expected overflow error")
	}

	ms.cache.Set("unknown", struct{}{}, time.Minute)
	if _, _, err := ms.readInt64("unknown"); err == nil {
		t.Fatalf("expected type error")
	}

	ms.cache.Set("int", int64(9), time.Minute)
	if val, ok, err := ms.readInt64("int"); err != nil || !ok || val != 9 {
		t.Fatalf("expected int64 value, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("u8", uint8(3), time.Minute)
	if val, ok, err := ms.readInt64("u8"); err != nil || !ok || val != 3 {
		t.Fatalf("expected uint8 conversion, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("int32", int32(4), time.Minute)
	if val, ok, err := ms.readInt64("int32"); err != nil || !ok || val != 4 {
		t.Fatalf("expected int32 conversion, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("int16", int16(2), time.Minute)
	if val, ok, err := ms.readInt64("int16"); err != nil || !ok || val != 2 {
		t.Fatalf("expected int16 conversion, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("int8", int8(1), time.Minute)
	if val, ok, err := ms.readInt64("int8"); err != nil || !ok || val != 1 {
		t.Fatalf("expected int8 conversion, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("uint32", uint32(6), time.Minute)
	if val, ok, err := ms.readInt64("uint32"); err != nil || !ok || val != 6 {
		t.Fatalf("expected uint32 conversion, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("uint", uint(8), time.Minute)
	if val, ok, err := ms.readInt64("uint"); err != nil || !ok || val != 8 {
		t.Fatalf("expected uint conversion, got %d ok=%v err=%v", val, ok, err)
	}

	ms.cache.Set("uint64-ok", uint64(10), time.Minute)
	if val, ok, err := ms.readInt64("uint64-ok"); err != nil || !ok || val != 10 {
		t.Fatalf("expected uint64 conversion, got %d ok=%v err=%v", val, ok, err)
	}

	if _, ok, err := ms.readInt64("missing"); err != nil || ok {
		t.Fatalf("expected missing key to return ok=false")
	}
}

// TestMemoryStoreInspectorVariants verifies metadata sizing and invalid cursor handling.
func TestMemoryStoreInspectorVariants(t *testing.T) {
	store := New(DefaultTTL, 0)
	store.cache.Set("string", "value", -1)
	store.cache.Set("other", struct{}{}, -1)

	page, err := store.ListPage(context.Background(), cachecore.ListPageOptions{})
	if err != nil {
		t.Fatalf("ListPage() error = %v", err)
	}
	if len(page.Entries) != 2 || page.Entries[1].Key != "string" || page.Entries[1].SizeBytes != len("value") {
		t.Fatalf("ListPage() = %+v", page)
	}
	if page.Entries[0].ExpiresAt != nil || page.Entries[1].ExpiresAt != nil {
		t.Fatalf("non-expiring entries reported expiration: %+v", page.Entries)
	}
	if _, err := store.ListPage(context.Background(), cachecore.ListPageOptions{Cursor: "invalid"}); err == nil {
		t.Fatal("ListPage() accepted an invalid cursor")
	}
}

// TestMemoryStoreAdditionalNumericVariants verifies historical string and int counter representations.
func TestMemoryStoreAdditionalNumericVariants(t *testing.T) {
	store := New(DefaultTTL, 0)
	store.cache.Set("bad-string", "not-a-number", time.Minute)
	if _, _, err := store.readInt64("bad-string"); err == nil {
		t.Fatal("readInt64 accepted a malformed string")
	}
	store.cache.Set("int", int(12), time.Minute)
	if value, ok, err := store.readInt64("int"); err != nil || !ok || value != 12 {
		t.Fatalf("readInt64(int) = %d, %v, %v", value, ok, err)
	}
	store.cache.Set("uint16", uint16(13), time.Minute)
	if value, ok, err := store.readInt64("uint16"); err != nil || !ok || value != 13 {
		t.Fatalf("readInt64(uint16) = %d, %v, %v", value, ok, err)
	}
}

// TestPeriodicEviction checks physical removal because Get hides expired values even without a sweep.
func TestPeriodicEviction(t *testing.T) {
	store := New(time.Millisecond, 2*time.Millisecond)
	if err := store.Set(t.Context(), "theme", []byte("dark"), 0); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for store.cache.ItemCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("periodic sweep left expired data in memory")
		}
		time.Sleep(time.Millisecond)
	}
}
