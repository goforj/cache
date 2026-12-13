package natscache

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"goforj.dev/cache/cachecore"
)

const (
	natsEnvelopeMarker = "cache-v1"
	defaultTTL         = 5 * time.Minute
	defaultPrefix      = "app"
)

var natsEnvelopeMagic = []byte("NCV1")

// KeyValue captures the subset of nats.KeyValue used by the store.
type KeyValue interface {
	Status() (nats.KeyValueStatus, error)
	Get(key string) (nats.KeyValueEntry, error)
	Put(key string, value []byte) (uint64, error)
	Create(key string, value []byte) (uint64, error)
	Update(key string, value []byte, last uint64) (uint64, error)
	Delete(key string, opts ...nats.DeleteOpt) error
	Purge(key string, opts ...nats.DeleteOpt) error
	ListKeys(opts ...nats.WatchOpt) (nats.KeyLister, error)
}

// Config configures a NATS JetStream KeyValue-backed cache store.
type Config struct {
	cachecore.BaseConfig
	KeyValue  KeyValue
	BucketTTL bool
}

type store struct {
	kv             KeyValue
	defaultTTL     time.Duration
	prefix         string
	scopePrefixStr string
	bucketTTL      bool
}

type envelope struct {
	Marker    string `json:"m"`
	Value     []byte `json:"v"`
	ExpiresAt int64  `json:"ea"`
}

// New builds a NATS-backed cachecore.Store.
//
// Defaults:
// - DefaultTTL: 5*time.Minute when zero
// - Prefix: "app" when empty
// - BucketTTL: false (TTL enforced in value envelope metadata)
// - KeyValue: required for real operations (nil allowed, operations return errors)
//
// Example: inject NATS key-value bucket via explicit driver config
//
//	var kv natscache.KeyValue // provided by your NATS setup
//	store := natscache.New(natscache.Config{
//		BaseConfig: cachecore.BaseConfig{
//			DefaultTTL: 5 * time.Minute,
//			Prefix:     "app",
//		},
//		KeyValue:  kv,
//		BucketTTL: false,
//	})
//	fmt.Println(store.Driver()) // nats
func New(cfg Config) cachecore.Store {
	ttl := cfg.DefaultTTL
	if ttl <= 0 {
		ttl = defaultTTL
	}
	prefix := cfg.Prefix
	if prefix == "" {
		prefix = defaultPrefix
	}
	backend := &store{
		kv:             cfg.KeyValue,
		defaultTTL:     ttl,
		prefix:         prefix,
		scopePrefixStr: "p." + encodeKeyPart(prefix) + ".k.",
		bucketTTL:      cfg.BucketTTL,
	}
	wrapped, _ := cachecore.WrapStore(backend, cfg.BaseConfig)
	return wrapped
}

// Driver identifies the backend for diagnostics and capability-specific behavior.
func (s *store) Driver() cachecore.Driver { return cachecore.DriverNATS }

// Ready verifies that the backend can serve cache operations.
func (s *store) Ready(_ context.Context) error {
	if s.kv == nil {
		return errors.New("nats cache key-value unavailable")
	}
	_, err := s.kv.Status()
	return err
}

// Get returns an owned copy of a stored value and distinguishes misses from failures.
func (s *store) Get(_ context.Context, key string) ([]byte, bool, error) {
	if s.kv == nil {
		return nil, false, errors.New("nats cache key-value unavailable")
	}
	body, _, ok, err := s.readEntry(s.cacheKey(key))
	return cloneBytes(body), ok, err
}

// readEntry derives bytes and expiration from the same revision for both reads and inspection.
func (s *store) readEntry(cacheKey string) ([]byte, int64, bool, error) {
	entry, err := s.kv.Get(cacheKey)
	if isMiss(err) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	if entry.Operation() == nats.KeyValueDelete || entry.Operation() == nats.KeyValuePurge {
		return nil, 0, false, nil
	}
	if s.bucketTTL {
		return entry.Value(), 0, true, nil
	}
	env, wrapped, err := decodeEnvelope(entry.Value())
	if err != nil {
		return nil, 0, false, err
	}
	if wrapped {
		if env.ExpiresAt > 0 && time.Now().UnixMilli() > env.ExpiresAt {
			_ = s.kv.Purge(cacheKey, nats.LastRevision(entry.Revision()))
			return nil, 0, false, nil
		}
		return env.Value, env.ExpiresAt, true, nil
	}
	return entry.Value(), 0, true, nil
}

// Set stores an owned copy of a value using the requested or default TTL.
func (s *store) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	if s.kv == nil {
		return errors.New("nats cache key-value unavailable")
	}
	var body []byte
	if s.bucketTTL {
		body = cloneBytes(value)
	} else {
		body = s.encodeEnvelope(value, ttl)
	}
	_, err := s.kv.Put(s.cacheKey(key), body)
	return err
}

// Add stores a value only when the key is currently absent.
func (s *store) Add(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	if s.kv == nil {
		return false, errors.New("nats cache key-value unavailable")
	}
	_, ok, err := s.Get(ctx, key)
	if err != nil {
		return false, err
	}
	if ok {
		return false, nil
	}
	var body []byte
	if s.bucketTTL {
		body = cloneBytes(value)
	} else {
		body = s.encodeEnvelope(value, ttl)
	}
	_, err = s.kv.Create(s.cacheKey(key), body)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, nats.ErrKeyExists) {
		return false, nil
	}
	return false, err
}

// LockAcquire atomically records owner when key is absent or its envelope revision is expired.
func (s *store) LockAcquire(_ context.Context, key string, owner []byte, ttl time.Duration) (bool, error) {
	if s.kv == nil {
		return false, errors.New("nats cache key-value unavailable")
	}
	if s.bucketTTL {
		return s.addBucketLock(key, owner)
	}
	body := s.encodeEnvelope(owner, ttl)
	cacheKey := s.cacheKey(key)
	entry, err := s.kv.Get(cacheKey)
	if isMiss(err) {
		return s.createLock(cacheKey, body)
	}
	if err != nil {
		return false, err
	}
	envelope, wrapped, err := decodeEnvelope(entry.Value())
	if err != nil {
		return false, err
	}
	if !wrapped || envelope.ExpiresAt <= 0 || time.Now().UnixMilli() <= envelope.ExpiresAt {
		return false, nil
	}
	if _, err := s.kv.Update(cacheKey, body, entry.Revision()); err != nil {
		if errors.Is(err, nats.ErrKeyExists) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// addBucketLock creates a lock in buckets whose server-side TTL removes expired entries.
func (s *store) addBucketLock(key string, owner []byte) (bool, error) {
	return s.createLock(s.cacheKey(key), cloneBytes(owner))
}

// createLock normalizes JetStream's conditional-create conflict into lock contention.
func (s *store) createLock(cacheKey string, body []byte) (bool, error) {
	if _, err := s.kv.Create(cacheKey, body); err != nil {
		if errors.Is(err, nats.ErrKeyExists) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// LockRelease deletes key only when its current revision still belongs to owner.
func (s *store) LockRelease(_ context.Context, key string, owner []byte) (bool, error) {
	if s.kv == nil {
		return false, errors.New("nats cache key-value unavailable")
	}
	cacheKey := s.cacheKey(key)
	entry, err := s.kv.Get(cacheKey)
	if err != nil {
		if isMiss(err) {
			return false, nil
		}
		return false, err
	}
	body := entry.Value()
	if !s.bucketTTL {
		envelope, wrapped, decodeErr := decodeEnvelope(body)
		if decodeErr != nil {
			return false, decodeErr
		}
		if wrapped {
			if envelope.ExpiresAt > 0 && time.Now().UnixMilli() > envelope.ExpiresAt {
				return false, nil
			}
			body = envelope.Value
		}
	}
	if !bytes.Equal(body, owner) {
		return false, nil
	}
	if err := s.kv.Delete(cacheKey, nats.LastRevision(entry.Revision())); err != nil {
		if isMiss(err) || errors.Is(err, nats.ErrKeyExists) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Increment atomically adds delta while preserving the store's TTL contract.
func (s *store) Increment(_ context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	if s.kv == nil {
		return 0, errors.New("nats cache key-value unavailable")
	}
	cacheKey := s.cacheKey(key)
	for attempt := 0; attempt < 16; attempt++ {
		var current int64
		var revision uint64

		entry, err := s.kv.Get(cacheKey)
		if err != nil {
			if !isMiss(err) {
				return 0, err
			}
		} else {
			if entry.Operation() == nats.KeyValueDelete || entry.Operation() == nats.KeyValuePurge {
				revision = 0
			} else {
				revision = entry.Revision()
				raw := entry.Value()
				if !s.bucketTTL {
					env, wrapped, decodeErr := decodeEnvelope(raw)
					if decodeErr != nil {
						return 0, decodeErr
					}
					if wrapped {
						raw = env.Value
						if env.ExpiresAt > 0 && time.Now().UnixMilli() > env.ExpiresAt {
							// Update the expired revision directly so a concurrent write wins the CAS.
							raw = nil
						}
					}
				}
				if len(raw) > 0 {
					parsed, parseErr := strconv.ParseInt(string(raw), 10, 64)
					if parseErr != nil {
						return 0, fmt.Errorf("cache key %q does not contain a numeric value", key)
					}
					current = parsed
				}
			}
		}

		next := current + delta
		body := []byte(strconv.FormatInt(next, 10))
		if !s.bucketTTL {
			body = s.encodeEnvelope(body, ttl)
		}
		if revision == 0 {
			_, err = s.kv.Create(cacheKey, body)
			if err == nil {
				return next, nil
			}
			if errors.Is(err, nats.ErrKeyExists) {
				continue
			}
			return 0, err
		}
		_, err = s.kv.Update(cacheKey, body, revision)
		if err == nil {
			return next, nil
		}
		if errors.Is(err, nats.ErrKeyExists) || isMiss(err) {
			continue
		}
		return 0, err
	}
	return 0, errors.New("nats increment exceeded retry limit")
}

// Decrement atomically subtracts delta while preserving the store's TTL contract.
func (s *store) Decrement(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	return s.Increment(ctx, key, -delta, ttl)
}

// Delete removes a key and treats an existing miss as success.
func (s *store) Delete(_ context.Context, key string) error {
	if s.kv == nil {
		return errors.New("nats cache key-value unavailable")
	}
	err := s.kv.Delete(s.cacheKey(key))
	if isMiss(err) {
		return nil
	}
	return err
}

// DeleteMany removes every requested key under the store's namespace.
func (s *store) DeleteMany(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		if err := s.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// Flush removes entries within the store's configured scope.
func (s *store) Flush(_ context.Context) error {
	if s.kv == nil {
		return errors.New("nats cache key-value unavailable")
	}
	lister, err := s.kv.ListKeys(nats.IgnoreDeletes())
	if err != nil {
		if errors.Is(err, nats.ErrNoKeysFound) {
			return nil
		}
		return err
	}
	defer func() { _ = lister.Stop() }()

	scopePrefix := s.scopePrefix()
	for key := range lister.Keys() {
		if !strings.HasPrefix(key, scopePrefix) {
			continue
		}
		if err := s.kv.Purge(key); err != nil && !isMiss(err) {
			return err
		}
	}
	for err := range lister.Error() {
		if err != nil {
			return err
		}
	}
	return nil
}

// cacheKey applies the configured namespace before a key reaches the backend.
func (s *store) cacheKey(key string) string {
	return s.scopePrefixStr + encodeKeyPart(key)
}

// scopePrefix returns the encoded JetStream subject prefix owned by this store.
func (s *store) scopePrefix() string { return s.scopePrefixStr }

// Capabilities reports the optional inspection operations supported by the store.
func (s *store) Capabilities() cachecore.InspectorCapabilities {
	return cachecore.InspectorCapabilities{
		CanList:   true,
		CanRead:   true,
		CanDelete: true,
		CanTTL:    !s.bucketTTL,
	}
}

// ListPage returns a filtered, deterministic page of inspectable cache entries.
func (s *store) ListPage(ctx context.Context, opts cachecore.ListPageOptions) (cachecore.ListPageResult, error) {
	if s.kv == nil {
		return cachecore.ListPageResult{}, errors.New("nats cache key-value unavailable")
	}
	lister, err := s.kv.ListKeys(nats.IgnoreDeletes())
	if err != nil {
		if errors.Is(err, nats.ErrNoKeysFound) {
			return cachecore.ListPageResult{}, nil
		}
		return cachecore.ListPageResult{}, err
	}
	defer func() { _ = lister.Stop() }()

	filter := cachecore.ListFilterTerm(opts)
	entries := make([]cachecore.CacheEntry, 0)
	scopePrefix := s.scopePrefix()
	for key := range lister.Keys() {
		if !strings.HasPrefix(key, scopePrefix) {
			continue
		}
		rawKey, err := decodeCacheKey(strings.TrimPrefix(key, scopePrefix))
		if err != nil {
			continue
		}
		if !strings.Contains(rawKey, filter) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return cachecore.ListPageResult{}, err
		}
		body, expiry, ok, err := s.readEntry(key)
		if err != nil {
			return cachecore.ListPageResult{}, err
		}
		if !ok {
			continue
		}
		entry := cachecore.CacheEntry{Key: rawKey, SizeBytes: len(body)}
		if expiry > 0 {
			entry.ExpiresAt = &expiry
		}
		entries = append(entries, entry)
	}
	for err := range lister.Error() {
		if err != nil {
			return cachecore.ListPageResult{}, err
		}
	}
	filtered := cachecore.FilterAndSortEntries(entries, "")
	offset, err := cachecore.DecodeOffsetCursor(opts.Cursor)
	if err != nil {
		return cachecore.ListPageResult{}, err
	}
	return cachecore.SliceEntries(filtered, offset, opts.Limit), nil
}

// encodeEnvelope stores expiration metadata beside NATS payload bytes in a versioned representation.
func (s *store) encodeEnvelope(value []byte, ttl time.Duration) []byte {
	if ttl <= 0 {
		ttl = s.defaultTTL
	}
	expiresAt := time.Now().Add(ttl).UnixMilli()
	body := make([]byte, 12+len(value))
	copy(body[:4], natsEnvelopeMagic)
	binary.BigEndian.PutUint64(body[4:12], uint64(expiresAt))
	copy(body[12:], value)
	return body
}

// decodeEnvelope validates and decodes the stored NATS value and expiration metadata.
func decodeEnvelope(body []byte) (envelope, bool, error) {
	if len(body) >= 12 && bytes.Equal(body[:4], natsEnvelopeMagic) {
		return envelope{
			Marker:    natsEnvelopeMarker,
			ExpiresAt: int64(binary.BigEndian.Uint64(body[4:12])),
			Value:     body[12:],
		}, true, nil
	}

	var env envelope
	if len(body) == 0 || body[0] != '{' {
		return env, false, nil
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return envelope{}, false, fmt.Errorf("decode nats cache envelope: %w", err)
	}
	if env.Marker != natsEnvelopeMarker {
		return envelope{}, false, nil
	}
	return env, true, nil
}

// isMiss normalizes JetStream's missing-key errors into the cache miss contract.
func isMiss(err error) bool {
	return errors.Is(err, nats.ErrKeyNotFound) || errors.Is(err, nats.ErrKeyDeleted)
}

// encodeKeyPart makes arbitrary cache key segments safe for JetStream subjects.
func encodeKeyPart(part string) string {
	if part == "" {
		return "_"
	}
	return base64.RawURLEncoding.EncodeToString([]byte(part))
}

// decodeCacheKey reverses JetStream key encoding and rejects entries outside the configured scope.
func decodeCacheKey(part string) (string, error) {
	if part == "_" {
		return "", nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

// cloneBytes protects store ownership by returning an independent byte slice.
func cloneBytes(value []byte) []byte {
	if value == nil {
		return nil
	}
	out := make([]byte, len(value))
	copy(out, value)
	return out
}
