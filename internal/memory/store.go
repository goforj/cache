// Package memory shares the in-process store between production and test caches.
package memory

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/patrickmn/go-cache"
	"goforj.dev/cache/cachecore"
	"goforj.dev/cache/internal/counter"
)

// DefaultTTL applies when a write omits its expiration.
const DefaultTTL = 5 * time.Minute

// Store owns the entries and lock state of one memory cache.
type Store struct {
	cache      *cache.Cache
	defaultTTL time.Duration
	mu         sync.Mutex
}

// New starts a periodic sweep only when cleanupInterval is positive.
// Expiration on access works independently of the sweep.
func New(defaultTTL, cleanupInterval time.Duration) *Store {
	if defaultTTL <= 0 {
		defaultTTL = DefaultTTL
	}
	return &Store{
		cache:      cache.New(defaultTTL, cleanupInterval),
		defaultTTL: defaultTTL,
	}
}

// Driver identifies the backend for diagnostics and capability-specific behavior.
func (s *Store) Driver() cachecore.Driver {
	return cachecore.DriverMemory
}

// Ready verifies that the backend can serve cache operations.
func (s *Store) Ready(context.Context) error {
	return nil
}

// Get returns an owned copy of a stored value and distinguishes misses from failures.
func (s *Store) Get(_ context.Context, key string) ([]byte, bool, error) {
	item, ok := s.cache.Get(key)
	if !ok {
		return nil, false, nil
	}
	body, ok := item.([]byte)
	if !ok {
		return nil, false, nil
	}
	clone := make([]byte, len(body))
	copy(clone, body)
	return clone, true, nil
}

// Set stores an owned copy of a value using the requested or default TTL.
func (s *Store) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = s.defaultTTL
	}
	clone := make([]byte, len(value))
	copy(clone, value)
	s.cache.Set(key, clone, ttl)
	return nil
}

// Add stores a value only when the key is currently absent.
func (s *Store) Add(_ context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = s.defaultTTL
	}
	// A hit avoids copying the value and formatting a duplicate-key error. Add still arbitrates concurrent misses.
	if _, found := s.cache.Get(key); found {
		return false, nil
	}
	clone := make([]byte, len(value))
	copy(clone, value)
	if err := s.cache.Add(key, clone, ttl); err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// LockAcquire atomically records owner when key is absent.
func (s *Store) LockAcquire(ctx context.Context, key string, owner []byte, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Add(ctx, key, owner, ttl)
}

// LockRelease deletes key only while it still belongs to owner.
func (s *Store) LockRelease(_ context.Context, key string, owner []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, ok := s.cache.Get(key)
	if !ok {
		return false, nil
	}
	value, ok := body.([]byte)
	if !ok || !bytes.Equal(value, owner) {
		return false, nil
	}
	s.cache.Delete(key)
	return true, nil
}

// Increment atomically adds delta while preserving the store's TTL contract.
func (s *Store) Increment(_ context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return s.adjust(key, delta, ttl, false)
}

// Decrement atomically subtracts delta while preserving the store's TTL contract.
func (s *Store) Decrement(_ context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return s.adjust(key, delta, ttl, true)
}

func (s *Store) adjust(key string, delta int64, ttl time.Duration, subtract bool) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, _, err := s.readInt64(key)
	if err != nil {
		return 0, err
	}
	next, err := counter.Adjust(current, delta, subtract)
	if err != nil {
		return 0, err
	}
	if ttl <= 0 {
		ttl = s.defaultTTL
	}
	s.cache.Set(key, []byte(strconv.FormatInt(next, 10)), ttl)
	return next, nil
}

// Delete removes a key and treats an existing miss as success.
func (s *Store) Delete(_ context.Context, key string) error {
	s.cache.Delete(key)
	return nil
}

// DeleteMany removes every requested key under the store's namespace.
func (s *Store) DeleteMany(_ context.Context, keys ...string) error {
	for _, key := range keys {
		s.cache.Delete(key)
	}
	return nil
}

// Flush removes entries within the store's configured scope.
func (s *Store) Flush(_ context.Context) error {
	s.cache.Flush()
	return nil
}

// Capabilities reports the optional inspection operations supported by the store.
func (s *Store) Capabilities() cachecore.InspectorCapabilities {
	return cachecore.InspectorCapabilities{
		CanList:   true,
		CanRead:   true,
		CanDelete: true,
		CanTTL:    true,
	}
}

// ListPage returns a filtered, deterministic page of inspectable cache entries.
func (s *Store) ListPage(_ context.Context, opts cachecore.ListPageOptions) (cachecore.ListPageResult, error) {
	offset, err := cachecore.DecodeOffsetCursor(opts.Cursor)
	if err != nil {
		return cachecore.ListPageResult{}, err
	}
	items := s.cache.Items()
	filter := cachecore.ListFilterTerm(opts)
	keys := make([]string, 0, len(items))
	for key := range items {
		if strings.Contains(key, filter) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	offset = min(offset, len(keys))
	end := min(offset+cachecore.NormalizeListLimit(opts.Limit), len(keys))
	entries := make([]cachecore.CacheEntry, 0, end-offset)
	for _, key := range keys[offset:end] {
		item := items[key]
		size := 0
		switch value := item.Object.(type) {
		case []byte:
			size = len(value)
		case string:
			size = len(value)
		}
		var expiresAt *int64
		if item.Expiration > 0 {
			exp := time.Unix(0, item.Expiration).UnixMilli()
			expiresAt = &exp
		}
		entries = append(entries, cachecore.CacheEntry{
			Key:       key,
			SizeBytes: size,
			ExpiresAt: expiresAt,
		})
	}
	result := cachecore.ListPageResult{Entries: entries, HasMore: end < len(keys)}
	if result.HasMore {
		result.NextCursor = cachecore.EncodeOffsetCursor(end)
	}
	return result, nil
}

// readInt64 accepts historical numeric representations while rejecting lossy conversions.
func (s *Store) readInt64(key string) (int64, bool, error) {
	body, ok := s.cache.Get(key)
	if !ok {
		return 0, false, nil
	}
	switch value := body.(type) {
	case []byte:
		n, err := strconv.ParseInt(string(value), 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("cache key %q does not contain a numeric value", key)
		}
		return n, true, nil
	case string:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("cache key %q does not contain a numeric value", key)
		}
		return n, true, nil
	case int:
		return int64(value), true, nil
	case int64:
		return value, true, nil
	case int32:
		return int64(value), true, nil
	case int16:
		return int64(value), true, nil
	case int8:
		return int64(value), true, nil
	case uint:
		return int64(value), true, nil
	case uint64:
		if value > uint64(^uint64(0)>>1) {
			return 0, false, fmt.Errorf("cache key %q overflows int64", key)
		}
		return int64(value), true, nil
	case uint32:
		return int64(value), true, nil
	case uint16:
		return int64(value), true, nil
	case uint8:
		return int64(value), true, nil
	default:
		return 0, false, fmt.Errorf("cache key %q does not contain a numeric value", key)
	}
}
