package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/wire"
)

// viewInboundLimit is the bound Peered gives a view-capable plugin's
// connection: the view data plus a wire envelope.
const viewInboundLimit = control.MaxPluginViewBytes + 64*1024

// limitQuery asks for 1024 points per host, so that valid view data can
// reach the inbound limit.
var limitQuery = control.PluginViewQuery{Metric: "cpu_percent", From: 0, To: 1023 * 60, Step: 60}

// limitDaemon is a daemon with one plugin grant g, and an owner's client.
type limitDaemon struct {
	d     *Dispatcher
	srv   *wire.Server
	core  *core.Core
	root  string
	owner *wire.Client
	log   *logBuffer
}

func startLimitDaemon(t *testing.T, g Grant) *limitDaemon {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	logbuf := &logBuffer{}
	log := slog.New(slog.NewTextHandler(logbuf, nil))
	d := NewDispatcher([]Grant{g}, log)
	c := &core.Core{Store: st, People: people.New([]people.Person{{Name: "owner", IDs: []string{"plugin:" + g.ID}}}, "owner", nil), PluginDashboard: d, Log: log}
	srv, err := wire.Listen(root, c.As(control.Caller{Principal: "owner", May: control.OpRead}), log)
	if err != nil {
		t.Fatal(err)
	}
	srv.Peered = func(a control.API, p *wire.Peer) { d.Peered(a, p) }
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	owner, err := wire.Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	return &limitDaemon{d: d, srv: srv, core: c, root: root, owner: owner, log: logbuf}
}

// connect connects plugin g with its token and waits until the dispatcher
// has its connection.
func (l *limitDaemon) connect(t *testing.T, g Grant, h wire.Handler) {
	t.Helper()
	token, err := l.srv.Issue(BindAs(l.core.As)(g.Caller()))
	if err != nil {
		t.Fatal(err)
	}
	client, err := wire.DialTokenHandler(l.root, token, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	for end := time.Now().Add(5 * time.Second); l.d.conn(g.ID) == nil; {
		if time.Now().After(end) {
			t.Fatal("plugin did not connect")
		}
		time.Sleep(time.Millisecond)
	}
}

// escapedViewData is view data for q that Validate accepts once decoded,
// whose encoding is longer than min bytes. Each point's reason is written
// with \u escapes, so the encoding is several times the decoded size, and
// no label is too long: only the size of the record is at fault.
func escapedViewData(t *testing.T, q control.PluginViewQuery, min int) json.RawMessage {
	t.Helper()
	// 64 × "a", the longest reason, each "a" written as a six-byte escape.
	reason := strings.Repeat(`\`+"u0061", 64)
	var b bytes.Buffer
	b.WriteString(`{"metric":"` + q.Metric + `","unit":"percent","status":"partial","series":[`)
	const closing = `]}]}`
	points := int((q.To-q.From)/q.Step + 1)
	for host := 0; b.Len()+len(closing) <= min; host++ {
		if host == control.MaxPluginViewHosts {
			t.Fatalf("valid view data cannot exceed %d bytes", min)
		}
		if host > 0 {
			b.WriteString(`]},`)
		}
		fmt.Fprintf(&b, `{"host":"h%d","points":[`, host)
		for i := 0; i < points && b.Len()+len(closing) <= min; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"at":%d,"value":null,"status":"missing","reason":"%s"}`, q.From+int64(i)*q.Step, reason)
		}
	}
	b.WriteString(closing)
	raw := json.RawMessage(b.Bytes())
	var data control.PluginViewData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatalf("view data does not decode: %v", err)
	}
	if err := data.Validate(q); err != nil {
		t.Fatalf("view data is not valid: %v", err)
	}
	return raw
}

func viewGrant() Grant {
	view := control.PluginView{Plugin: "metrics", ID: "status", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}, Audience: "owner"}
	return Grant{ID: "metrics", Scopes: []string{"s"}, Operations: []string{"Threads"}, DashboardViews: []control.PluginView{view}}
}

// viewHandler answers plugin_view with the record that the query's metric
// names: "small" view data, or the raw record in big.
func viewHandler(big json.RawMessage) wire.Handler {
	return func(_ context.Context, op string, raw json.RawMessage) (any, error) {
		if op != control.OpPluginView {
			return nil, nil
		}
		var r control.PluginViewCall
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.Query.Metric == "big" {
			return big, nil
		}
		v := 1.0
		return control.PluginViewData{Metric: r.Query.Metric, Unit: "percent", Status: "ok", Series: []control.PluginViewSeries{{Host: "local", Points: []control.PluginViewPoint{{At: r.Query.From, Value: &v, Status: "ok"}}}}}, nil
	}
}

func viewRequest(metric string) control.PluginViewRequest {
	q := limitQuery
	q.Metric = metric
	return control.PluginViewRequest{Plugin: "metrics", View: "status", Query: q}
}

// A view-capable plugin that answers plugin_view with a record over its
// inbound limit loses its connection: the daemon stops reading at the
// limit instead of buffering the record and refusing it afterwards.
func TestViewPluginRecordOverInboundLimitClosesConnection(t *testing.T) {
	g := viewGrant()
	l := startLimitDaemon(t, g)
	q := limitQuery
	q.Metric = "big"
	big := escapedViewData(t, q, viewInboundLimit)
	l.connect(t, g, viewHandler(big))
	ctx := context.Background()
	if _, err := l.owner.PluginView(ctx, viewRequest("small")); err != nil {
		t.Fatalf("a small view read failed: %v", err)
	}
	if _, err := l.owner.PluginView(ctx, viewRequest("big")); err == nil {
		t.Fatal("a record over the inbound limit was accepted")
	}
	// Read returns only after the connection's reader stopped; a record that
	// was read whole leaves the connection open.
	if l.d.conn(g.ID) != nil {
		t.Fatalf("the plugin's connection is still open after a %d-byte record; limit %d", len(big), viewInboundLimit)
	}
	// The server logs why the connection ended once its reader returns.
	for end := time.Now().Add(5 * time.Second); !strings.Contains(l.log.String(), "inbound message too large"); {
		if time.Now().After(end) {
			t.Fatalf("the connection did not end on the inbound limit; logs: %s", l.log.String())
		}
		time.Sleep(time.Millisecond)
	}
}

// View data over MaxPluginViewBytes, in a record under the inbound limit,
// is refused by the decoder's size check, and the connection stays usable.
func TestViewPluginDataOverViewBoundRefused(t *testing.T) {
	g := viewGrant()
	l := startLimitDaemon(t, g)
	q := limitQuery
	q.Metric = "big"
	big := escapedViewData(t, q, control.MaxPluginViewBytes)
	if len(big) >= viewInboundLimit-1024 {
		t.Fatalf("view data of %d bytes does not fit under the inbound limit", len(big))
	}
	l.connect(t, g, viewHandler(big))
	ctx := context.Background()
	if _, err := l.owner.PluginView(ctx, viewRequest("big")); err == nil {
		t.Fatalf("view data of %d bytes, over %d, was accepted", len(big), control.MaxPluginViewBytes)
	}
	if l.d.conn(g.ID) == nil {
		t.Fatal("a record under the inbound limit closed the connection")
	}
	if _, err := l.owner.PluginView(ctx, viewRequest("small")); err != nil {
		t.Fatalf("a small view read after the refused one failed: %v", err)
	}
}

// A plugin that declares no view keeps the connection's existing framing:
// an answer larger than a view plugin's inbound limit is still read.
func TestNoViewPluginKeepsInboundLimit(t *testing.T) {
	g := Grant{ID: "plain", Scopes: []string{"s"}, Operations: []string{"Threads"}}
	l := startLimitDaemon(t, g)
	big := json.RawMessage(`"` + strings.Repeat("x", 2*viewInboundLimit) + `"`)
	stopping := make(chan struct{}, 1)
	l.connect(t, g, func(_ context.Context, op string, _ json.RawMessage) (any, error) {
		if op != control.OpPluginStopping {
			return nil, nil
		}
		stopping <- struct{}{}
		return big, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	l.d.Stopping(ctx, g)
	select {
	case <-stopping:
	default:
		t.Fatal("plugin_stopping did not reach the plugin")
	}
	if strings.Contains(l.log.String(), "plugin_stopping not taken") || l.d.conn(g.ID) == nil {
		t.Fatalf("a plugin without views lost its connection on a %d-byte answer; logs: %s", len(big), l.log.String())
	}
}
