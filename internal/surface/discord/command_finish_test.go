package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"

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
	for _, state := range []string{"gone", "expired", "restart", "retry"} {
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
			if state == "retry" {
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
