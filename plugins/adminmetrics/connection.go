package adminmetrics

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Connection speaks only the existing public 4.x plugin lifecycle and Threads
// operations. There is deliberately no plugin_view operation before #1239 lands.
type Connection struct {
	conn       net.Conn
	scan       *bufio.Scanner
	writeGate  chan struct{}
	callGate   chan struct{}
	next       uint64
	pendingMu  sync.Mutex
	pendingID  uint64
	pending    chan envelope
	done       chan struct{}
	grantReady chan struct{}
	scopes     []string
	stopping   atomic.Bool
}
type envelope struct {
	ID     uint64          `json:"id"`
	Op     string          `json:"op,omitempty"`
	Args   any             `json:"args,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func Connect(ctx context.Context, path, token string) (*Connection, error) {
	if token == "" || path == "" {
		return nil, errors.New("plugin connection unavailable")
	}
	conn, e := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if e != nil {
		return nil, errors.New("plugin connection unavailable")
	}
	return connect(ctx, conn, token)
}
func connect(ctx context.Context, conn net.Conn, token string) (*Connection, error) {
	c := &Connection{conn: conn, writeGate: make(chan struct{}, 1), callGate: make(chan struct{}, 1), done: make(chan struct{}), grantReady: make(chan struct{})}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c.scan = bufio.NewScanner(conn)
	c.scan.Buffer(make([]byte, 4096), 1<<20)
	if c.write(ctx, struct {
		Version string `json:"version"`
		Token   string `json:"token"`
	}{"4.6", token}) != nil || !c.scan.Scan() {
		conn.Close()
		return nil, errors.New("plugin handshake unavailable")
	}
	var hello struct {
		Version string `json:"version"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(c.scan.Bytes(), &hello) != nil || !strings.HasPrefix(hello.Version, "4.") || hello.Error != "" {
		conn.Close()
		return nil, errors.New("plugin handshake refused")
	}
	conn.SetDeadline(time.Time{})
	go c.read()
	return c, nil
}
func acquire(ctx context.Context, gate chan struct{}) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case gate <- struct{}{}:
		return nil
	}
}
func (c *Connection) write(ctx context.Context, v any) error {
	if e := acquire(ctx, c.writeGate); e != nil {
		return e
	}
	defer func() { <-c.writeGate }()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.conn.SetWriteDeadline(deadline)
	// Cancellation without a deadline must interrupt an in-progress write too.
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { c.conn.SetWriteDeadline(time.Now()); close(stopped) })
	e := json.NewEncoder(c.conn).Encode(v)
	if !stop() {
		<-stopped
	}
	if e != nil {
		c.conn.Close()
	} // A partial JSON frame cannot be reused safely.
	return e
}

func (c *Connection) read() {
	defer close(c.done)
	defer c.conn.Close()
	for c.scan.Scan() {
		var m envelope
		if json.Unmarshal(c.scan.Bytes(), &m) != nil {
			return
		}
		if m.Op != "" {
			r := envelope{ID: m.ID, Result: json.RawMessage(`{}`)}
			switch m.Op {
			case "plugin_started":
				select {
				case <-c.grantReady:
					return
				default:
				}
				data, _ := json.Marshal(m.Args)
				var grant control.PluginStarted
				if json.Unmarshal(data, &grant) != nil || grant.Plugin != "admin-metrics" || !slices.Contains(grant.Operations, "Threads") {
					return
				}
				c.scopes = append([]string{}, grant.Scopes...)
				close(c.grantReady)
			case "plugin_stopping":
				c.stopping.Store(true)
			default:
				r.Result = nil
				r.Error = &struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				}{"not_supported", "operation not supported"}
			}
			if c.write(context.Background(), r) != nil {
				return
			}
			if m.Op == "plugin_stopping" {
				return
			}
			continue
		}
		c.pendingMu.Lock()
		if c.pending != nil && m.ID == c.pendingID {
			c.pending <- m
			c.pending = nil
		}
		c.pendingMu.Unlock()
	}
}
func (c *Connection) Done() <-chan struct{} { return c.done }
func (c *Connection) Close() error          { return c.conn.Close() }
func (c *Connection) Threads(ctx context.Context, _ control.Filter) ([]control.ThreadInfo, error) {
	if e := acquire(ctx, c.callGate); e != nil {
		return nil, errors.New("thread read unavailable")
	}
	defer func() { <-c.callGate }()
	if ctx.Err() != nil {
		return nil, errors.New("thread read unavailable")
	}
	c.next++
	id := c.next
	reply := make(chan envelope, 1)
	c.pendingMu.Lock()
	c.pendingID = id
	c.pending = reply
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		if c.pendingID == id {
			c.pending = nil
		}
		c.pendingMu.Unlock()
	}()
	if c.write(ctx, envelope{ID: id, Op: "Threads", Args: struct {
		Filter struct{} `json:"filter"`
	}{}}) != nil {
		return nil, errors.New("thread read unavailable")
	}
	select {
	case <-ctx.Done():
		return nil, errors.New("thread read unavailable")
	case <-c.done:
		return nil, errors.New("thread read unavailable")
	case m := <-reply:
		if m.ID != id || m.Error != nil {
			return nil, errors.New("thread read unavailable")
		}
		var rows []control.ThreadInfo
		if len(m.Result) == 0 || json.Unmarshal(m.Result, &rows) != nil {
			return nil, errors.New("thread read unavailable")
		}
		return rows, nil
	}
}

func (c *Connection) Stopping() bool { return c.stopping.Load() }
func (c *Connection) GrantScopes(ctx context.Context) ([]string, error) {
	if ctx.Err() != nil {
		return nil, errors.New("grant unavailable")
	}
	select {
	case <-ctx.Done():
		return nil, errors.New("grant unavailable")
	case <-c.done:
		return nil, errors.New("grant unavailable")
	case <-c.grantReady:
		return append([]string{}, c.scopes...), nil
	default:
		return nil, errors.New("grant unavailable")
	}
}
