package cache

import (
	"bytes"
	"context"
	"errors"
	"time"
)

// loadKey separates stale fallback from callers that require a fresh value.
type loadKey struct {
	key   string
	stale bool
}

// pendingLoad publishes an immutable result when done closes.
type pendingLoad struct {
	done  chan struct{}
	body  []byte
	stale bool
	err   error
}

// rememberMiss coordinates only misses so hits never contend on the load map.
func (c *Cache) rememberMiss(ctx context.Context, key string, ttl, staleTTL time.Duration, allowStale bool, fn func(context.Context) ([]byte, error)) ([]byte, bool, error) {
	if c.loads == nil {
		return c.fill(ctx, key, ttl, staleTTL, allowStale, fn)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	id := loadKey{key, allowStale}
	flight := &pendingLoad{done: make(chan struct{})}
	if existing, ok := c.loads.LoadOrStore(id, flight); ok {
		active := existing.(*pendingLoad)
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-active.done:
			return bytes.Clone(active.body), active.stale, active.err
		}
	}
	// A panic or Goexit must release waiters without intercepting the leader's panic.
	flight.err = errors.New("cache loader exited without returning")
	defer func() { c.loads.Delete(id); close(flight.done) }()
	// An earlier loader may have finished between the first miss and registration.
	body, ok, err := c.store.Get(ctx, key)
	stale := false
	if err == nil && !ok {
		body, stale, err = c.fill(ctx, key, ttl, staleTTL, allowStale, fn)
	}
	flight.body, flight.stale, flight.err = bytes.Clone(body), stale, err
	return body, stale, err
}

// fill stores successful loads and consults a stale copy only after a loader error.
func (c *Cache) fill(ctx context.Context, key string, ttl, staleTTL time.Duration, allowStale bool, fn func(context.Context) ([]byte, error)) ([]byte, bool, error) {
	value, err := fn(ctx)
	if err != nil {
		if allowStale {
			body, ok, readErr := c.getBytes(ctx, key+staleSuffix)
			if readErr == nil && ok {
				return body, true, nil
			}
			if readErr != nil {
				err = errors.Join(err, readErr)
			}
		}
		return nil, false, err
	}
	if err := c.setBytes(ctx, key, value, ttl); err != nil {
		return nil, false, err
	}
	if allowStale {
		if staleTTL <= 0 {
			staleTTL = ttl
		}
		if staleTTL > 0 {
			_ = c.setBytes(ctx, key+staleSuffix, value, staleTTL)
		}
	}
	return value, false, nil
}
