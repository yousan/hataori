package runner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

func TestSubscriptionCodecHeldInputRecheckedAtWrite(t *testing.T) {
	for _, id := range []string{"1", firstInputID} {
		t.Run(id, func(t *testing.T) {
			x := storedReader(t, claudeCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			shared := true
			c := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log, People: people.New([]people.Person{{Name: "owner"}, {Name: "member", IDs: []string{"chat:m"}}}, "owner", map[string][]string{"s": {"member"}}), Subscriptions: &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return shared }}}
			x.r.RevalidateInitial = c.RevalidateInitial
			x.r.RevalidatePending = c.RevalidatePending
			x.hooks(hookLine("start", captured(t, "plain/hooks/01-SessionStart.json", nil)), hookLine("prompt", captured(t, "plain/hooks/02-UserPromptSubmit.json", nil)))
			x.step() // the real captured running turn makes the codec retain new input
			text := "accepted while billing is shared"
			if id == firstInputID {
				if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='idle' WHERE id=1`); err != nil {
					t.Fatal(err)
				}
				if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Send, Principal: "member", From: "chat:m", Text: text}); err != nil {
					t.Fatal(err)
				}
				b, _ := json.Marshal(firstInput{Principal: "member", From: "chat:m", Text: text, Sent: true})
				if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=1`, string(b)); err != nil {
					t.Fatal(err)
				}
			} else {
				b, _ := json.Marshal(session.PendingInput{Input: control.Input{Text: text}, Origin: &session.InputOrigin{Principal: "member", From: "chat:m", Text: text}})
				if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(1,1,?)`, string(b)); err != nil {
					t.Fatal(err)
				}
			}
			a, err := x.lv.codec.Input(agent.Input{ID: id, Text: text})
			if err != nil || len(a.Keys)+len(a.Write) > 0 {
				t.Fatalf("input was not held: %+v %v", a, err)
			}
			shared = false
			x.hooks(hookLine("stop", captured(t, "plain/hooks/03-Stop.json", nil)))
			b := x.r.read(x.lv)
			writes := 0
			for _, a := range b.actions {
				if len(a.Inputs) == 0 {
					continue
				}
				writes++
				if err := x.r.act(x.lv, a); !errors.Is(err, core.ErrForbidden) {
					t.Fatalf("held input reached transport: %v", err)
				}
			}
			if writes == 0 {
				t.Fatal("capture did not release held input")
			}
		})
	}
}

func TestSubscriptionWebhookCompletesThroughRealRunner(t *testing.T) {
	f := newFixture(t, options{}) // fake pipe agent; no terminal or external service
	f.core.People = people.New([]people.Person{{Name: "owner", IDs: []string{ownerFrom}}, {Name: "hook", IDs: []string{"chat:hook"}}}, "owner", map[string][]string{"s": {"hook"}})
	f.core.Subscriptions = &core.Subscriptions{}
	f.run.RevalidateInitial = f.core.RevalidateInitial
	f.run.RevalidatePending = f.core.RevalidatePending
	a := f.core.As(control.Caller{From: "chat:hook", Webhook: true, Scopes: []string{"s"}, May: all})
	_, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "hook", Thread: "t", Repo: "file:///unused", Input: control.Input{Text: "text hello\nend"}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "webhook turn end", 5*time.Second, f.has("turn_ended", 1))
	var reason string
	if err := f.st.DB.QueryRow(`SELECT coalesce(reason,'') FROM turns ORDER BY id DESC LIMIT 1`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason == string(agent.NotDelivered) {
		t.Fatal("webhook provenance lost during launch")
	}
}
