package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type pendingViewConn struct{ entered, release, done chan struct{} }

func (c *pendingViewConn) Done() <-chan struct{} { return c.done }
func (c *pendingViewConn) Request(ctx context.Context, _ string, _ any, result any) error {
	close(c.entered)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.release:
	}
	return json.Unmarshal([]byte(`{"metric":"cpu_percent","unit":"percent","status":"ok","series":[{"host":"local","points":[{"at":100,"value":0,"status":"ok"}]}]}`), result)
}

func TestPluginViewRevocationInvalidatesRegrantedReply(t *testing.T) {
	g := Grant{ID: "metrics", DashboardViews: []control.PluginView{{Plugin: "metrics", ID: "status", Audience: "owner", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}}}}
	for _, mode := range []string{"revoke-regrant", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			d := NewDispatcher([]Grant{g}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			conn := &pendingViewConn{entered: make(chan struct{}), release: make(chan struct{}), done: make(chan struct{})}
			d.conns["metrics"] = []Conn{conn}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := d.Read(ctx, control.PluginViewRequest{Plugin: "metrics", View: "status", Query: control.PluginViewQuery{Metric: "cpu_percent", From: 100, To: 100, Step: 60}})
				done <- err
			}()
			<-conn.entered
			if mode == "revoke-regrant" {
				d.SetDashboardViews(nil)
				d.SetDashboardViews([]Grant{g})
				close(conn.release)
			} else {
				cancel()
			}
			if err := <-done; !errors.Is(err, control.ErrPluginViewUnavailable) {
				t.Fatal("old or timed-out reply retained data authority")
			}
		})
	}
}
