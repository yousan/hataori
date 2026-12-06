package wire

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

// DialTokenWait is DialToken with a bounded restart grace period for the
// initial connection and later reconnects. Only missing/refused socket dials
// are retried, never hellos or requests that the daemon may have received.
// The caller's context also bounds the initial connection.
func DialTokenWait(ctx context.Context, root, token string, wait time.Duration) (*Client, error) {
	if token == "" {
		return nil, errors.New("wire: no token")
	}
	path, err := clientPath(root)
	if err != nil {
		return nil, err
	}
	c := &Client{path: path, version: Version, token: token, dialWait: wait}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.open(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) dialConnection(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	for {
		conn, err := d.DialContext(ctx, "unix", c.path)
		if err == nil {
			return conn, nil
		}
		if c.dialWait > 0 && ctx.Err() != nil {
			return nil, restartDialError(ctx, err)
		}
		if c.dialWait <= 0 || (!errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED)) {
			return nil, err
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, restartDialError(ctx, err)
		case <-timer.C:
		}
	}
}

func restartDialError(ctx context.Context, last error) error {
	return fmt.Errorf("daemon may be restarting; could not reconnect; retry the tool call: %w (last dial: %v)", ctx.Err(), last)
}
