package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestSubscriptionNoticeClassificationRestartAndChanges(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	// The operator identifies all of hook's accounts as automation. Merely
	// having a webhook-looking ID, or no observed human messages, proves nothing.
	// human also has an automation identity: mixed identities remain candidates.
	config := `{"trigger":"!go","idle":"30m","owner":"owner","people":[{"name":"owner","ids":["chat:o"]},{"name":"human","ids":["chat:h","chat:mixed-webhook"]},{"name":"hook","ids":["chat:123"],"automation":true},{"name":"unknown","ids":["chat:456"]}],"scopes":[{"key":"s","client":"chat","enabled":true,"people":["human","hook"]}],"drivers":{"chat":{}}}`
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	run := func(raw string, shared bool, want int) {
		t.Helper()
		cfg, err := instance.ParseConfig([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		st, err := store.Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		c := &core.Core{Store: st, Log: lg, People: cfg.People, Agent: "agent", Scopes: map[string]core.Scope{"s": {Enabled: true, Owner: "chat"}}, Subscriptions: &core.Subscriptions{}}
		c.Subscriptions.Probe = func(context.Context, core.LoginAccount) bool { return shared }
		d := fake.New()
		f := &chat.FrontEnd{Name: "chat", People: cfg.People, Driver: d, Log: lg, Outbox: &chat.Outbox{Store: st, Client: "chat", Driver: d, Log: lg}}
		subscriptionStartupNotice(ctx, c, []*chat.FrontEnd{f})
		var n int
		if err := st.DB.QueryRow(`SELECT count(*) FROM chat_outbox`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("messages=%d want %d", n, want)
		}
		if !shared {
			var message string
			if err := st.DB.QueryRow(`SELECT message FROM chat_outbox ORDER BY id DESC LIMIT 1`).Scan(&message); err != nil {
				t.Fatal(err)
			}
			var posted struct{ Text string }
			if err := json.Unmarshal([]byte(message), &posted); err != nil {
				t.Fatal(err)
			}
			message = posted.Text
			expected := "s: human"
			if strings.Contains(raw, `"people":["unknown","hook","human"]`) {
				expected += ", unknown"
			}
			if !strings.HasSuffix(message, expected) {
				t.Fatalf("classification: %s", message)
			}
			if !strings.Contains(message, "cannot perform human thread actions (for example start threads, send input, answer requests, stop work, close or remove threads, attach terminals or workers, or link threads)") || !strings.Contains(message, "API-billed") {
				t.Fatalf("not actionable: %s", message)
			}
			// The notification annotation cannot supply webhook provenance to core.
			caller := control.Caller{From: "chat:123", Scopes: []string{"s"}, May: control.OpStart}
			if err := c.CheckConversationCall(caller, "s"); !errors.Is(err, core.ErrForbidden) {
				t.Fatalf("annotation authorized a human: %v", err)
			}
			caller.Webhook = true
			if err := c.CheckConversationCall(caller, "s"); err != nil {
				t.Fatalf("verified webhook refused: %v", err)
			}
		}
	}
	run(config, false, 1)
	run(config, false, 1) // new store connection, frontend and core: a daemon restart
	changed := strings.Replace(config, `"people":["human","hook"]`, `"people":["unknown","hook","human"]`, 1)
	run(changed, false, 2)
	run(changed, false, 2)
	run(config, false, 3) // returning to a previously seen set is still a change
	run(config, true, 3)  // clear the set without posting an empty notice
	run(config, false, 4)
}
