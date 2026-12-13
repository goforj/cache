package rediscache

import (
	"context"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomodule/redigo/redis"
)

type testClient struct {
	*redis.Pool
	srv     *miniredis.Miniredis
	fail    string
	evalErr error
}

// newTestClient exercises the Redis protocol instead of reimplementing cache semantics in a stub.
func newTestClient(t *testing.T) *testClient {
	srv := miniredis.RunT(t)
	client := &testClient{Pool: newPool(Config{Addr: srv.Addr()}), srv: srv}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// mustRead checks the encoded bytes before the cache wrapper decodes them.
func mustRead(t *testing.T, c *testClient, key string) string {
	t.Helper()
	v, err := c.srv.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// GetContext allows individual commands to fail independently of connection setup.
func (c *testClient) GetContext(ctx context.Context) (redis.Conn, error) {
	conn, err := c.Pool.GetContext(ctx)
	if err != nil {
		return nil, err
	}
	return failingConn{conn.(redis.ConnWithContext), c.fail, c.evalErr}, nil
}

type failingConn struct {
	redis.ConnWithContext
	fail    string
	evalErr error
}

// DoContext injects errors only at the requested command boundary.
func (c failingConn) DoContext(ctx context.Context, cmd string, args ...any) (any, error) {
	if cmd == "" {
		switch c.fail {
		case "drain":
			return nil, errors.New("drain failed")
		case "short":
			return []any{}, nil
		}
	}
	if cmd == "EVAL" && c.evalErr != nil {
		return nil, c.evalErr
	}
	if c.fail != "" && cmd == c.fail {
		return nil, errors.New("failed " + cmd)
	}
	return c.ConnWithContext.DoContext(ctx, cmd, args...)
}

// Send simulates an interrupted pipeline before Redigo has a reply to read.
func (c failingConn) Send(cmd string, args ...any) error {
	if cmd == c.fail {
		return errors.New("send failed")
	}
	return c.ConnWithContext.Send(cmd, args...)
}
