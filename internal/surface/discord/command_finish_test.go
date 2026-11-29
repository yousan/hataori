package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

type dashboardLinks struct{ n int }

func (l *dashboardLinks) NewLink(context.Context, string, control.Way) (string, error) {
	l.n++
	return "https://dashboard.example/signin#t=fixture-only", nil
}

// Replay the real command and DM shapes through the actual front end. Only
// the command name/privacy and the DELETE's route are composed; DELETE uses
// captured message deletion status/body, since it decodes no route-specific
// payload. No new service capture or live credential is needed.
func TestDashboardAcknowledgementDeliveryAndDismissal(t *testing.T) {
	for _, name := range []string{"commands/gw-01-INTERACTION_CREATE.json", "commands/gw-02-INTERACTION_CREATE.json"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			r := newFakeREST(t)
			d := testDriver(t, botID(t), r, nil)
			in := payload(t, name)
			in["data"].(map[string]any)["name"] = "dashboard"
			d.commands = map[string]surface.CommandSpec{"dashboard": {Name: "dashboard", Private: true}}
			conv := d.interactionConv(decodeInteraction(t, in))
			user := in["member"].(map[string]any)["user"].(map[string]any)
			p := people.New([]people.Person{{Name: "owner", IDs: []string{"discord:" + id(user["id"])}}}, "owner", nil)
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "state"), 0700); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { st.Close() })
			lg := slog.New(slog.NewTextHandler(io.Discard, nil))
			links := &dashboardLinks{}
			c := &core.Core{Store: st, People: p, Log: lg, SignIn: links}
			fe := &chat.FrontEnd{Name: "discord", Driver: d, People: p, Log: lg, API: c.As,
				Outbox: &chat.Outbox{Store: st, Client: "discord", Driver: d, Log: lg},
				Scopes: map[string]chat.Scope{conv.Channel: {Enabled: true}}}
			r.serve(t, ackKey(in), "commands/rest-command-ack-thread.json")
			r.serve(t, "POST /users/@me/channels", "person/rest-open-direct.json")
			dm := "POST /channels/" + id(payload(t, "person/rest-open-direct.json")["id"]) + "/messages"
			r.serve(t, dm, "person/rest-post-button.json")
			del := "DELETE " + answerKey(in)
			r.serve(t, del, "bot/rest-delete.json")
			for range 2 {
				if err := d.dispatch(ctx, "INTERACTION_CREATE", bytes.NewReader(raw(t, in)), fe); err != nil {
					t.Fatal(err)
				}
			}
			if links.n != 1 || r.called(dm) != 1 || r.called(del) != 1 {
				t.Fatal("delivery or dismissal missing or duplicated")
			}
			b, _ := content(t, r.requests(ackKey(in))[0])
			if b["data"].(map[string]any)["flags"] != 64.0 {
				t.Fatal("command response is not private")
			}
			r.mu.Lock()
			calls := append([]string(nil), r.calls...)
			r.mu.Unlock()
			if len(calls) != 5 || calls[0] != ackKey(in) || calls[2] != dm || calls[3] != del {
				t.Fatal("want acknowledgement, DM, DELETE, then duplicate acknowledgement only")
			}
			var notices string
			if err := st.DB.QueryRowContext(ctx, `SELECT group_concat(message) FROM chat_notices`).Scan(&notices); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(notices, "fixture-only") || strings.Contains(notices, in["token"].(string)) {
				t.Fatal("a credential entered durable receipts")
			}
		})
	}
}

func decodeInteraction(t *testing.T, in map[string]any) wireInteraction {
	t.Helper()
	var w wireInteraction
	if err := json.Unmarshal(raw(t, in), &w); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestFinishCommandGoneExpiredAndRetry(t *testing.T) {
	for _, state := range []string{"gone", "expired", "restart", "retry", "transient"} {
		t.Run(state, func(t *testing.T) {
			r := newFakeREST(t)
			d := testDriver(t, botID(t), r, nil)
			in, c := command(t, d, r, "commands/gw-02-INTERACTION_CREATE.json", "commands/rest-command-ack-thread.json")
			key := "DELETE " + answerKey(in)
			commandID, _ := snowflake.Parse(c.ID)
			wrong := *c.Reply
			wrong.Conv.Channel = "another-channel"
			if err := d.FinishCommand(context.Background(), wrong); err == nil || r.called(key) != 0 {
				t.Fatal("a foreign response reference was accepted")
			}
			switch state {
			case "gone":
				r.serve(t, key, "bot/rest-delete-again.json")
			case "expired":
				d.answers[commandID].at = time.Now().Add(-answerWithin - time.Second)
			case "restart":
				d = testDriver(t, botID(t), r, nil)
			case "transient":
				r.serveJSON(t, key, 503, map[string]any{"code": 0, "message": "fixture transient failure"})
				r.serve(t, key, "bot/rest-delete.json")
			case "retry":
				// Mutated failure body deliberately repeats a secret-bearing route.
				r.serveJSON(t, key, 403, map[string]any{"code": 50013, "message": key})
				if err := d.FinishCommand(context.Background(), *c.Reply); err == nil || strings.Contains(err.Error(), in["token"].(string)) || strings.Contains(err.Error(), "/webhooks/") || errors.Unwrap(errors.Unwrap(err)) != nil {
					t.Fatal("cleanup failure not safely reported")
				}
				r.serve(t, key, "bot/rest-delete.json")
			}
			for range 2 {
				if err := d.FinishCommand(context.Background(), *c.Reply); err != nil {
					t.Fatal(err)
				}
			}
			want := 1
			if state == "expired" || state == "restart" {
				want = 0
			}
			if state == "retry" || state == "transient" {
				want = 2
			}
			if r.called(key) != want {
				t.Fatalf("DELETE requests=%d, want %d", r.called(key), want)
			}
			if a := d.answers[commandID]; a != nil && a.token != "" {
				t.Fatal("completed handle retains credential")
			}
		})
	}
}

func TestDuplicateCommandKeepsOriginalResponseLifetime(t *testing.T) {
	r := newFakeREST(t)
	d := testDriver(t, botID(t), r, nil)
	var logged bytes.Buffer
	d.log = slog.New(slog.NewTextHandler(&logged, nil))
	in, c := command(t, d, r, "commands/gw-02-INTERACTION_CREATE.json", "commands/rest-command-ack-thread.json")
	commandID, _ := snowflake.Parse(c.ID)
	original := d.answers[commandID]
	for _, refused := range []bool{false, true} {
		if refused {
			// A second acknowledgement can be rejected. The deliberately
			// mutated message checks that even an echoed route is scrubbed.
			r.serveJSON(t, ackKey(in), 400, map[string]any{"code": 40060, "message": ackKey(in)})
		}
		s := newSink()
		if err := d.dispatch(context.Background(), "INTERACTION_CREATE", bytes.NewReader(raw(t, in)), s); err != nil {
			t.Fatal(err)
		}
		if d.answers[commandID] != original || len(s.commands) != 1 || s.commands[0].Reply == nil || *s.commands[0].Reply != *c.Reply {
			t.Fatal("duplicate replaced the original handle or lost its response")
		}
	}
	if strings.Contains(logged.String(), in["token"].(string)) || strings.Contains(logged.String(), "/interactions/") {
		t.Fatal("acknowledgement failure logged an interaction credential")
	}
}

type commandLogBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *commandLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *commandLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestCommandLibraryLogsDoNotContainCredentials(t *testing.T) {
	for _, state := range []string{"limited", "malformed"} {
		t.Run(state, func(t *testing.T) {
			var logged commandLogBuffer
			lg := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
			previous := slog.Default()
			slog.SetDefault(lg)
			t.Cleanup(func() { slog.SetDefault(previous) })
			r := newFakeREST(t)
			d := newDriver(botID(t), "fixture-bot-token", r.URL, "ws://127.0.0.1:1", lg)
			d.identity.passed.Store(true)
			in, c := command(t, d, r, "commands/gw-02-INTERACTION_CREATE.json", "commands/rest-command-ack-thread.json")
			key := "DELETE " + answerKey(in)
			if state == "limited" {
				// Replay the actual route-limit headers and response, on the
				// composed interaction DELETE route; the library retries it.
				r.serve(t, key, "second/rest-rate-limited.json")
				r.serve(t, key, "bot/rest-delete.json")
			} else {
				// Mutated captured error shape exercises dependency decode logs.
				r.serveJSON(t, key, 403, map[string]any{"code": "invalid-integer", "message": key})
			}
			err := d.FinishCommand(context.Background(), *c.Reply)
			if state == "limited" && (err != nil || r.called(key) != 2) {
				t.Fatal("rate-limited cleanup did not retry to success")
			}
			if state == "malformed" && err == nil {
				t.Fatal("malformed failure was accepted")
			}
			lg.Warn("fixture completion outcome", "err", err)
			logs := logged.String()
			if strings.Contains(logs, in["token"].(string)) || strings.Contains(logs, "/webhooks/") || strings.Contains(logs, "/interactions/") {
				t.Fatal("dependency diagnostics exposed an interaction credential")
			}
		})
	}
}

func TestCommandGatewayLogsDoNotContainCredentials(t *testing.T) {
	var logged commandLogBuffer
	lg := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r := newFakeREST(t)
	r.serve(t, "GET /users/@me", "bot/rest-users-me.json")
	ready := capture(t, "bot/gw-01-READY.json")
	frame := capture(t, "commands/gw-02-INTERACTION_CREATE.json")
	in := frame["d"].(map[string]any)
	r.serve(t, ackKey(in), "commands/rest-command-ack-thread.json")
	// Replay only the captured dispatch frames through the real transport.
	// HELLO/heartbeat lifecycle is outside this logger regression. Omitting
	// HELLO avoids starting the dependency's unrelated heartbeat goroutine.
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for _, msg := range []map[string]any{ready, frame} {
			if err := conn.WriteJSON(msg); err != nil {
				return
			}
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(g.Close)
	d := newDriver(botID(t), "fixture-bot-token", r.URL, "ws"+strings.TrimPrefix(g.URL, "http"), lg)
	s := newSink()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, s) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-s.got:
	case <-time.After(10 * time.Second):
		t.Fatal("no fixture command")
	}
	if strings.Contains(logged.String(), in["token"].(string)) || strings.Contains(logged.String(), "fixture-bot-token") {
		t.Fatal("gateway diagnostics exposed a credential")
	}
}
