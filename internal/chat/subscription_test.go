package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestSubscriptionMessages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		shared bool
	}{{"subscription", false}, {"api", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{})
			notices := 0
			f.core.Subscriptions = &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return tc.shared }, Refused: func(ctx context.Context, scope, person string) {
				notices++
				if err := f.fe.SubscriptionRefused(ctx, scope, "start:"+person); err != nil {
					t.Error(err)
				}
			}}
			f.deliver(chanConv, fake.Person(hook), "!go repo:https://example.com/r.git human")
			if got := len(f.threads()); (got == 1) != tc.shared {
				t.Fatalf("human opened %d threads, shared=%v", got, tc.shared)
			}
			if !tc.shared {
				lines := f.log.lines()
				if len(lines) != 1 || !strings.Contains(lines[0], `msg="control call refused"`) || !strings.Contains(lines[0], `reason="`+core.SubscriptionReason+`"`) || !strings.Contains(lines[0], "person=hook") || !strings.Contains(lines[0], "scope=c1") || !strings.Contains(lines[0], "agent=agent") {
					t.Fatalf("refusal: %v", lines)
				}
				f.deliver(chanConv, fake.Person(hook), "!go repo:https://example.com/r.git human again")
				if notices != 1 {
					t.Fatalf("notices=%d", notices)
				}
			}
			before := len(f.threads())
			f.deliver(chanConv, fake.Person(owner), "!go repo:https://example.com/r.git owner")
			f.deliver(chanConv, fake.Webhook(hook), "!go repo:https://example.com/r.git automation")
			if len(f.threads()) != before+2 {
				t.Fatalf("owner/webhook starts: %v", f.log.lines())
			}
			f.deliver(chanConv, fake.Webhook(outsider), "!go repo:https://example.com/r.git unlisted")
			if len(f.threads()) != before+2 {
				t.Fatal("unlisted webhook started")
			}
			f.settled(t, chanConv)
			shown := 0
			for _, s := range postsIn(f.driver, chanConv) {
				if s == core.SubscriptionNotice {
					shown++
				}
			}
			want := 0
			if !tc.shared {
				want = 1
			}
			if shown != want {
				t.Fatalf("shown=%d want %d", shown, want)
			}
		})
	}
}

func TestSubscriptionQuestionStopCommandAndFollowupRefused(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	f.core.Subscriptions = &core.Subscriptions{}
	var turn uint64
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT pos FROM events WHERE thread_id=? AND kind='turn_started' ORDER BY pos DESC LIMIT 1`, id).Scan(&turn); err != nil {
		t.Fatal(err)
	}
	token := stopChoice(id, turn).Token
	before := len(f.runner.handed())
	acts := []func(){
		func() { f.deliver(f.conv(id), fake.Person(hook), "hello") },
		func() { f.command(chanConv, fake.Person(hook), "new-refused", newCommand, newArgs("hello")...) },
		func() { f.command(f.conv(id), fake.Person(hook), "stop-refused", stopCommand) },
		func() {
			f.fe.Choice(surface.Selection{Ref: surface.MessageRef{Conv: f.conv(id), ID: "stop-line"}, Author: fake.Person(hook), Token: token, Tokens: []string{token}})
		},
	}
	for i, act := range acts {
		n := len(f.log.lines())
		act()
		lines := f.log.lines()[n:]
		if len(lines) != 1 || !strings.Contains(lines[0], core.SubscriptionReason) {
			t.Errorf("action %d: %v", i, lines)
		}
	}
	if len(f.runner.handed()) != before || f.runner.stops != 0 || len(f.threads()) != 1 {
		t.Fatalf("refusal changed runner: %+v", f.runner)
	}
}

func TestSubscriptionQuestionButtonAndReplyRefused(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	m := &session.Machine{Store: f.fe.Outbox.Store}
	if err := m.Apply(context.Background(), 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "which?", Choices: []string{"one", "two"}}}}); err != nil {
		t.Fatal(err)
	}
	var handle string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT handle FROM requests WHERE session_id=1`).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	f.core.Subscriptions = &core.Subscriptions{}
	token := askToken + handle + "#0"
	before := len(f.runner.handed())
	for _, act := range []func(){func() { f.deliver(f.conv(id), fake.Person(hook), "one") }, func() {
		f.fe.Choice(surface.Selection{Ref: surface.MessageRef{Conv: f.conv(id), ID: "question"}, Author: fake.Person(hook), Token: token})
	}} {
		n := len(f.log.lines())
		act()
		lines := f.log.lines()[n:]
		if len(lines) != 1 || !strings.Contains(lines[0], core.SubscriptionReason) {
			t.Fatalf("question refusal: %v", lines)
		}
	}
	if len(f.runner.handed()) != before {
		t.Fatal("answer delivered")
	}
	var state string
	f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM requests WHERE handle=?`, handle).Scan(&state)
	if state != "open" {
		t.Fatalf("question state=%s", state)
	}
}

// A failed outbox write must not mark the changed set as notified.
func TestSubscriptionStartupNoticeRollsBackWithOutbox(t *testing.T) {
	f := newFront(t, workspaces{})
	ctx := context.Background()
	if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER reject_subscription_notice BEFORE INSERT ON chat_outbox BEGIN SELECT RAISE(FAIL,'unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.SubscriptionStartupNotice(ctx, "restriction A"); err == nil {
		t.Fatal("failed outbox accepted")
	}
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_notices WHERE message LIKE 'subscription-start-set:%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("retained failed receipt: %d %v", n, err)
	}
	if _, err := f.core.Store.DB.Exec(`DROP TRIGGER reject_subscription_notice`); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.SubscriptionStartupNotice(ctx, "restriction A"); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.SubscriptionStartupNotice(ctx, "restriction A"); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE message LIKE '%restriction A%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("retry notice: %d %v", n, err)
	}
}
