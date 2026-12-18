package discord

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// The captured /dashboard command, in a channel and in a thread, makes a
// sign-in link whose direct message Discord refuses with the captured 403.
// The deferred private response is then replaced, once, with the fixed
// text saying no direct message could be sent: it carries no link and no
// interaction credential, the response is not dismissed, and no delivery
// is recorded. Delivered again, the command makes nothing more.
func TestDashboardDirectMessageRefusedSettlesPrivately(t *testing.T) {
	catalog, err := textcatalog.Load(os.DirFS("../../chat/textcatalog/data"))
	if err != nil {
		t.Fatal(err)
	}
	refused, err := catalog.Render("dashboard.link.dm_failed", "en", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, answer string }{
		{"commands/gw-01-INTERACTION_CREATE.json", "commands/rest-command-answer-channel.json"},
		{"commands/gw-02-INTERACTION_CREATE.json", "commands/rest-command-answer-thread.json"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			ctx := context.Background()
			r := newFakeREST(t)
			d := testDriver(t, botID(t), r, nil)
			in := payload(t, tc.command)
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
				Outbox: &chat.Outbox{Store: st, Client: "discord", Driver: d, Log: lg, Retry: 5 * time.Millisecond},
				Scopes: map[string]chat.Scope{conv.Channel: {Enabled: true}}}
			run, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { fe.Outbox.Run(run); close(done) }()
			t.Cleanup(func() { cancel(); <-done })

			open := "POST /users/@me/channels"
			dm := "POST /channels/" + id(payload(t, "person/rest-open-direct.json")["id"]) + "/messages"
			patch := "PATCH " + answerKey(in)
			del := "DELETE " + answerKey(in)
			r.serve(t, ackKey(in), "commands/rest-command-ack-thread.json")
			r.serve(t, open, "person/rest-open-direct.json")
			// The captured refusal of another request: its status and
			// error body are what a refused direct message decodes.
			r.serve(t, dm, "second/rest-delete-thread-refused.json")
			r.serve(t, patch, tc.answer)
			dispatch := func() {
				t.Helper()
				if err := d.dispatch(ctx, "INTERACTION_CREATE", bytes.NewReader(raw(t, in)), fe); err != nil {
					t.Fatal(err)
				}
			}

			dispatch()
			for deadline := time.Now().Add(5 * time.Second); r.called(patch) == 0; {
				if time.Now().After(deadline) {
					t.Fatal("the command was not answered")
				}
				time.Sleep(5 * time.Millisecond)
			}
			// Delivered again, as after a resumed session; then time for a
			// second answer, if there were one.
			dispatch()
			time.Sleep(50 * time.Millisecond)

			if links.n != 1 {
				t.Fatalf("%d links made, want 1", links.n)
			}
			if r.called(open) != 1 || r.called(dm) != 1 {
				t.Fatalf("direct message opened %d and posted %d times, want 1 and 1", r.called(open), r.called(dm))
			}
			if n := r.called(patch); n != 1 {
				t.Fatalf("answered %d times, want 1", n)
			}
			if n := r.called(del); n != 0 {
				t.Fatalf("response dismissed %d times after a refused direct message", n)
			}
			r.mu.Lock()
			calls := append([]string(nil), r.calls...)
			r.mu.Unlock()
			// Nothing else is posted: the only answer is the private PATCH,
			// and the second delivery is only acknowledged again.
			if want := []string{ackKey(in), open, dm, patch, ackKey(in)}; !slices.Equal(calls, want) {
				t.Fatalf("calls %q, want %q", calls, want)
			}
			sent := r.requests(patch)[0]
			if bytes.Contains(sent.body, []byte("fixture-only")) || bytes.Contains(sent.body, []byte("dashboard.example")) || bytes.Contains(sent.body, []byte(in["token"].(string))) {
				t.Fatalf("answer %s carries the link or the interaction credential", sent.body)
			}
			b, _ := content(t, sent)
			if b["content"] != refused {
				t.Fatalf("answered with %q, want %q", b["content"], refused)
			}
			var receipts int
			if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_notices WHERE message LIKE 'dashboard-delivered:%'`).Scan(&receipts); err != nil {
				t.Fatal(err)
			}
			if receipts != 0 {
				t.Fatalf("%d delivery receipts after a refused direct message", receipts)
			}
			var notices string
			if err := st.DB.QueryRowContext(ctx, `SELECT coalesce(group_concat(message), '') FROM chat_notices`).Scan(&notices); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(notices, "dashboard:"+id(in["id"])) {
				t.Fatalf("notices %q: the command was not recorded, so the receipt check proves nothing", notices)
			}
			if strings.Contains(notices, "fixture-only") || strings.Contains(notices, in["token"].(string)) {
				t.Fatal("a credential entered durable receipts")
			}
		})
	}
}
