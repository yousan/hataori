package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func subscriptionPeople(f *fixture) {
	f.core.People = people.New([]people.Person{{Name: "owner", IDs: []string{"chat:o1", "other:o2"}}, {Name: "member", IDs: []string{"chat:human", "chat:hook"}}, {Name: "automation", IDs: []string{"supervisor:s", "plugin:test"}}}, "owner", map[string][]string{"s": {"member", "automation"}})
}
func TestSubscriptionOwnerIDsAndAutomationGrants(t *testing.T) {
	for _, tc := range []struct {
		from string
		hook bool
		want bool
	}{{"chat:o1", false, true}, {"other:o2", false, true}, {"chat:human", false, false}, {"chat:hook", true, true}, {"chat:hook", false, false}, {"supervisor:s", false, true}, {"plugin:test", false, true}, {"chat:unknown", true, false}, {"supervisor:other", false, false}} {
		t.Run(tc.from+string(rune('0'+boolInt(tc.hook))), func(t *testing.T) {
			f := newFixture(t, fakeOwner{key: "thread"})
			subscriptionPeople(f)
			f.core.Subscriptions = &Subscriptions{}
			a := f.core.As(control.Caller{From: tc.from, Webhook: tc.hook, Scopes: []string{"s"}, May: control.OpStart})
			id, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "start", Input: control.Input{Text: "go"}})
			if tc.want {
				if err != nil || id == 0 {
					t.Fatalf("allowed: %v", err)
				}
			} else if !errors.Is(err, ErrForbidden) || id != 0 || f.runner.Calls() != "" {
				t.Fatalf("refused: id=%d err=%v calls=%s", id, err, f.runner.Calls())
			}
			// Automation does not grant an operation absent from May.
			_, err = f.core.As(control.Caller{From: tc.from, Webhook: tc.hook, Scopes: []string{"s"}}).Start(context.Background(), control.StartRequest{Scope: "s", Key: "not-granted"})
			if !errors.Is(err, ErrForbidden) {
				t.Fatal("operation grant bypass")
			}
		})
	}
}
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
func TestSubscriptionActualAgentAndConfiguration(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "thread"})
	subscriptionPeople(f)
	f.core.Agents = map[string]AgentDefaults{"fake": {}, "other": {}}
	f.core.Subscriptions = &Subscriptions{Probe: func(_ context.Context, l LoginAccount) bool {
		return l.Machine == "local" && l.Agent == "fake" && l.ConfigDir == ""
	}}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
	if id, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "override", Agent: "other", Input: control.Input{Text: "go"}}); id != 0 || !errors.Is(err, ErrForbidden) {
		t.Fatalf("agent override: %d %v", id, err)
	}
	id, sid := f.running(t, "owner-start")
	raw, _ := json.Marshal(struct{ Spec agent.Spec }{agent.Spec{ConfigDir: "/fixture/other-profile"}})
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET spec=? WHERE id=?`, string(raw), sid); err != nil {
		t.Fatal(err)
	}
	before := f.runner.Calls()
	if err := a.Send(context.Background(), id, "bad-profile", control.Input{Text: "go"}, control.Refuse); !errors.Is(err, ErrForbidden) {
		t.Fatalf("profile override: %v", err)
	}
	if f.runner.Calls() != before {
		t.Fatal("rejected input reached runner")
	}
	if !strings.Contains(f.log.String(), SubscriptionReason) {
		t.Fatal("missing refusal")
	}
}
func TestSubscriptionQuestionAnswerRefused(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "thread"})
	subscriptionPeople(f)
	_, sid := f.running(t, "start")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q", Text: "Which?", Choices: []string{"one", "two"}}})
	var handle string
	if err := f.core.Store.DB.QueryRow(`SELECT handle FROM requests WHERE session_id=?`, sid).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	f.core.Subscriptions = &Subscriptions{}
	before := f.runner.Calls()
	err := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: control.OpAnswer}).Answer(context.Background(), control.RequestID(handle), control.Answer{Text: "one"})
	if !errors.Is(err, ErrForbidden) || f.runner.Calls() != before {
		t.Fatalf("answer: %v calls=%s", err, f.runner.Calls())
	}
}

func TestSubscriptionMixedDestinationsKeepAPILoginsUsable(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "thread"})
	subscriptionPeople(f)
	f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}, "remote": {}}}
	f.core.Subscriptions = &Subscriptions{Probe: func(_ context.Context, l LoginAccount) bool { return l.Machine == "remote" && l.Agent == "fake" }}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all}).(*api)
	allowed, err := a.subscriptionDestinations(context.Background(), "Start", "s", "fake", "")
	if err != nil || !allowed["remote"] || allowed["local"] {
		t.Fatalf("automatic destinations=%v err=%v", allowed, err)
	}
	if err := a.subscriptionStart(context.Background(), "Start", "s", "fake", "remote"); err != nil {
		t.Fatalf("explicit API machine: %v", err)
	}
	if err := a.subscriptionStart(context.Background(), "Start", "s", "fake", "local"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("subscription machine: %v", err)
	}

}

func TestSubscriptionRevalidatesQueuedInputAndRetainsWebhook(t *testing.T) {
	for _, webhook := range []bool{false, true} {
		t.Run(fmt.Sprint(webhook), func(t *testing.T) {
			f := newFixture(t, fakeOwner{key: "thread"})
			subscriptionPeople(f)
			shared := true
			f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return shared }}
			id, sid := f.running(t, "owner")
			a := f.core.As(control.Caller{From: "chat:human", Webhook: webhook, Scopes: []string{"s"}, May: all})
			if err := a.Send(context.Background(), id, "pending-member", control.Input{Text: "retained work"}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			var pending int64
			if err := f.core.Store.DB.QueryRow(`SELECT max(id) FROM pending_inputs WHERE session_id=?`, sid).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			shared = false
			err := f.core.RevalidatePending(context.Background(), sid, pending)
			if webhook && err != nil || !webhook && !errors.Is(err, ErrForbidden) {
				t.Fatalf("pending recheck webhook=%v: %v", webhook, err)
			}
			if !webhook {
				var saved string
				if err := f.core.Store.DB.QueryRow(`SELECT data FROM machine_rejected_inputs WHERE session_id=?`, sid).Scan(&saved); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(saved, "retained work") {
					t.Fatal("refused accepted work was not preserved")
				}
			}
		})
	}
}
func TestSubscriptionRevalidatesInitialAndKeepsRejectedInput(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "thread"})
	subscriptionPeople(f)
	shared := true
	f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return shared }}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
	id, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "member-start", Input: control.Input{Text: "retain this initial work"}})
	if err != nil {
		t.Fatal(err)
	}
	var sid int64
	f.core.Store.DB.QueryRow(`SELECT max(id) FROM sessions WHERE thread_id=?`, id).Scan(&sid)
	shared = false
	ctx := f.core.PrepareInitial(context.Background(), sid)
	var refused error
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		refused = f.core.RevalidateInitial(ctx, tx, sid)
		if errors.Is(refused, ErrForbidden) {
			return nil
		}
		return refused
	}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(refused, ErrForbidden) {
		t.Fatalf("initial accepted after login changed: %v", refused)
	}
	var raw, archived string
	f.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=?`, sid).Scan(&raw)
	if err := f.core.Store.DB.QueryRow(`SELECT data FROM machine_rejected_inputs WHERE session_id=?`, sid).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	if raw != "" || !strings.Contains(archived, "retain this initial work") {
		t.Fatalf("initial=%q archive=%q", raw, archived)
	}
}

func TestSubscriptionExistingRemoteAPISession(t *testing.T) {
	f, id, _, _ := awayFixture(t)
	subscriptionPeople(f)
	f.core.Subscriptions = &Subscriptions{Probe: func(_ context.Context, l LoginAccount) bool { return l.Machine == "build" && l.Agent == "fake" }}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all}).(*api)
	if _, err := a.actThread(context.Background(), control.OpSend, "Send", id); err != nil {
		t.Fatalf("actual remote API login: %v", err)
	}
}
func TestSubscriptionWebhookSurvivesFailedStartRetry(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "thread"})
	subscriptionPeople(f)
	f.core.Subscriptions = &Subscriptions{}
	a := f.core.As(control.Caller{From: "chat:hook", Webhook: true, Scopes: []string{"s"}, May: all})
	id, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "hook-start", Repo: trustRepo, Input: control.Input{Text: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.core.current(context.Background(), f.core.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: []string{".mcp.json"}})
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all | control.OpTrust})
	if err := owner.Trust(context.Background(), id, sid, []string{".mcp.json"}); err != nil {
		t.Fatal(err)
	}
	next, _, err := f.core.current(context.Background(), f.core.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	if next == sid {
		t.Fatal("no retry")
	}
	if err := f.core.Store.Update(context.Background(), func(tx *store.Tx) error { return f.core.RevalidateInitial(context.Background(), tx, next) }); err != nil {
		t.Fatalf("webhook retry lost provenance: %v", err)
	}
}

func TestSubscriptionLegacyPendingUsesAcceptedOrigin(t *testing.T) {
	for _, tc := range []struct {
		from   string
		shared bool
	}{{"chat:o1", false}, {"chat:human", true}} {
		f := newFixture(t, fakeOwner{key: "thread"})
		subscriptionPeople(f)
		id, sid := f.running(t, "owner")
		a := f.core.As(control.Caller{From: tc.from, Scopes: []string{"s"}, May: all})
		if err := a.Send(context.Background(), id, "legacy", control.Input{Text: "retained legacy work"}, control.Deliver); err != nil {
			t.Fatal(err)
		}
		var pending int64
		f.core.Store.DB.QueryRow(`SELECT max(id) FROM pending_inputs WHERE session_id=?`, sid).Scan(&pending)
		// Produced before the subscription policy existed: authority is empty.
		var authority string
		f.core.Store.DB.QueryRow(`SELECT authority FROM pending_inputs WHERE id=?`, pending).Scan(&authority)
		if authority != "" {
			t.Fatal("fixture is not a legacy row")
		}
		f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return tc.shared }}
		if err := f.core.RevalidatePending(context.Background(), sid, pending); err != nil {
			t.Fatalf("legacy caller %s: %v", tc.from, err)
		}
		if _, err := f.core.Store.DB.Exec(`UPDATE pending_inputs SET data='{"text":"unknown legacy work"}' WHERE id=?`, pending); err != nil {
			t.Fatal(err)
		}
		if err := f.core.RevalidatePending(context.Background(), sid, pending); !errors.Is(err, ErrMachineUnchecked) {
			t.Fatalf("unattributed input must remain held: %v", err)
		}
	}
}

func TestSubscriptionUnplacedAPIStartCanBeCanceled(t *testing.T) {
	f, _, _, available := placementFixture(t)
	subscriptionPeople(f)
	*available = false
	f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return true }}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all | control.OpClose})
	id, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "waiting-api", Thread: "api", Input: control.Input{Text: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.CloseThread(context.Background(), id); err != nil {
		t.Fatalf("cancel unplaced API start: %v", err)
	}
}

func TestSubscriptionLegacyAnswersUseTheirAcceptedCallerTurn(t *testing.T) {
	for _, tc := range []struct {
		from   string
		shared bool
	}{{"chat:o1", false}, {"chat:human", true}} {
		f := newFixture(t, fakeOwner{key: "thread"})
		subscriptionPeople(f)
		_, sid := f.running(t, "owner")
		f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "legacy-question", Text: "which?", Choices: []string{"one", "two"}}})
		var handle string
		if err := f.core.Store.DB.QueryRow(`SELECT handle FROM requests WHERE session_id=?`, sid).Scan(&handle); err != nil {
			t.Fatal(err)
		}
		a := f.core.As(control.Caller{From: tc.from, Scopes: []string{"s"}, May: all})
		if err := a.Answer(context.Background(), control.RequestID(handle), control.Answer{Text: "one"}); err != nil {
			t.Fatal(err)
		}
		var pending int64
		var authority string
		if err := f.core.Store.DB.QueryRow(`SELECT id,authority FROM pending_inputs WHERE session_id=? AND request!=''`, sid).Scan(&pending, &authority); err != nil {
			t.Fatal(err)
		}
		if authority != "" {
			t.Fatal("fixture must come from the old single-machine writer")
		}
		f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return tc.shared }}
		if err := f.core.RevalidatePending(context.Background(), sid, pending); err != nil {
			t.Fatalf("legacy answer %s: %v", tc.from, err)
		}
	}
}

func TestSubscriptionWithdrawalPreservesAnotherTurnAndWrittenInput(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "thread"})
	subscriptionPeople(f)
	id, sid := f.running(t, "owner")
	var old int64
	f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id=? AND ended_at IS NULL`, sid).Scan(&old)
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	if err := f.owner.Send(context.Background(), id, "new-owner-turn", control.Input{Text: "owner work"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	var current int64
	f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id=? AND ended_at IS NULL`, sid).Scan(&current)
	raw, _ := json.Marshal(FirstInput{Principal: "member", From: "chat:human", Sent: true, TurnID: old, Text: "old queued initial"})
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=?`, string(raw), sid); err != nil {
		t.Fatal(err)
	}
	f.core.Subscriptions = &Subscriptions{}
	ctx := f.core.PrepareInitial(context.Background(), sid)
	err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		err := f.core.RevalidateInitial(ctx, tx, sid)
		if errors.Is(err, ErrForbidden) {
			return nil
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var ended sql.NullInt64
	if err := f.core.Store.DB.QueryRow(`SELECT ended_at FROM turns WHERE id=?`, current).Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended.Valid {
		t.Fatal("subscription withdrawal ended another caller's turn")
	}
	// This transport already began while the login was shared. A later submit
	// belongs to that write, not a fresh accepted action under the new login.
	b, _ := json.Marshal(session.PendingInput{Input: control.Input{Text: "partly written"}, Origin: &session.InputOrigin{Principal: "member", From: "chat:human"}})
	res, err := f.core.Store.DB.Exec(`INSERT INTO pending_inputs(session_id,data,written) VALUES(?,?,2)`, sid, string(b))
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := res.LastInsertId()
	if err := f.core.RevalidatePending(context.Background(), sid, pending); err != nil {
		t.Fatalf("already-written input relabeled undelivered: %v", err)
	}
}
