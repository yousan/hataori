package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

var outsideSource = []control.OutsideText{{Kind: "message", ID: "outside-message"}}

func markOutside(t *testing.T, c *Core, id control.ThreadID, key string) {
	t.Helper()
	if err := c.Store.Update(context.Background(), func(tx *store.Tx) error {
		return store.MarkConversation(context.Background(), tx, id, key, outsideSource)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOutsideInputAndMarkCommitTogether(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "conversation")
	// The second source fails after the first source has been inserted.
	bad := append(append([]control.OutsideText(nil), outsideSource...), control.OutsideText{})
	if err := k.fixture.owner.Send(ctx, id, "bad", control.Input{Text: "NEVER-GIVEN", Outside: bad}, control.Refuse); err == nil {
		t.Fatal("invalid provenance accepted")
	}
	marks, err := store.CurrentMarks(ctx, k.core.Store.DB, id)
	if err != nil || len(marks) != 0 || strings.Contains(k.runner.Calls(), "NEVER-GIVEN") {
		t.Fatalf("partial delivery: %v, %v, %s", marks, err, k.runner.Calls())
	}
	if err := k.fixture.owner.Send(ctx, id, "good", control.Input{Text: "OUTSIDE-GIVEN", Outside: outsideSource}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	marks, err = store.CurrentMarks(ctx, k.core.Store.DB, id)
	if err != nil || len(marks) != 1 || !strings.Contains(k.runner.Calls(), store.OutsideLine(outsideSource)) {
		t.Fatalf("delivery without mark/notice: %v, %v, %s", marks, err, k.runner.Calls())
	}
	var saved string
	if err := k.core.Store.DB.QueryRow(`SELECT outside FROM turns ORDER BY id DESC LIMIT 1`).Scan(&saved); err != nil || !strings.Contains(saved, "outside-message") {
		t.Fatalf("turn did not retain its mark: %q, %v", saved, err)
	}
	// These are internal fields. A session's JSON cannot set a mark.
	var input control.Input
	if err := json.Unmarshal([]byte(`{"text":"hello","outside":[{"kind":"message","id":"forged"}]}`), &input); err != nil || len(input.Outside) != 0 {
		t.Fatalf("socket set internal provenance: %+v, %v", input, err)
	}
}

func TestOutsideActChangesWithinTheSameTurn(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, target := proposalFixture(t)
	caller := control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpRead | control.OpSend | control.OpStart | control.OpAsk,
		AsksIn: asksIn, RefuseBusy: true, ProposeOutside: true}
	api := f.core.As(caller)
	if err := api.Send(ctx, target, "before", control.Input{Text: "BEFORE"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Start(ctx, control.StartRequest{Scope: "s", Key: "before-start", Thread: "before-start", Input: control.Input{Text: "BEFORE-START"}}); err != nil {
		t.Fatal(err)
	}
	sid, _, _ := f.core.current(ctx, f.core.Store.DB, target)
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q", Text: "Which?"}})
	var turn int64
	f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id = (SELECT max(id) FROM sessions WHERE thread_id = ?) AND ended_at IS NULL`, int64(asksIn)).Scan(&turn)
	if err := f.owner.Send(ctx, asksIn, "outside", control.Input{Text: "outside text", Outside: outsideSource}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	proposalOf(t, api.Send(ctx, target, "after-answer", control.Input{Text: "AFTER-ANSWER"}, control.Refuse))
	_, err := api.Start(ctx, control.StartRequest{Scope: "s", Key: "after-start", Thread: "after-start", Input: control.Input{Text: "AFTER-START"}})
	proposalOf(t, err)
	if strings.Contains(f.runner.Calls(), "AFTER") {
		t.Fatalf("marked action reached runner: %s", f.runner.Calls())
	}
	for _, data := range eventsOf(t, f, asksIn, "proposal_made") {
		if !strings.Contains(data, "outside-message") {
			t.Fatalf("proposal omitted provenance: %s", data)
		}
	}
	var markedTurn string
	if err := f.core.Store.DB.QueryRow(`SELECT outside FROM turns WHERE id = ?`, turn).Scan(&markedTurn); err != nil || !strings.Contains(markedTurn, "outside-message") {
		t.Fatalf("same turn was not marked: %s, %v", markedTurn, err)
	}
	// An interrupt request identifies its source in every autonomy too.
	running, _ := f.running(t, "interrupt-target")
	if _, err := api.AskInterrupt(ctx, running, "interrupt", "please stop"); err != nil {
		t.Fatal(err)
	}
	if data := eventsOf(t, f, asksIn, "approval_asked"); len(data) != 1 || !strings.Contains(data[0], "outside-message") {
		t.Fatalf("interrupt omitted provenance: %v", data)
	}
}

func TestOutsideMarkSurvivesSleepReopenRestartAndReplacement(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "conversation")
	markOutside(t, k.core, id, "")
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, AsksIn: id, ProposeOutside: true}
	check := func(when string) {
		t.Helper()
		_, err := k.core.As(caller).Start(ctx, control.StartRequest{Scope: "s", Key: when, Input: control.Input{Text: "start"}})
		proposalOf(t, err)
	}
	check("ready")
	sid := k.session(t, id)
	if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.IdleTimeout}); err != nil {
		t.Fatal(err)
	}
	check("asleep")
	if err := k.fixture.owner.Send(ctx, id, "resume", control.Input{Text: "resume"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	check("resuming")
	k.agentEvent(t, sid, 2, agent.Event{Kind: agent.SessionReady, SessionID: "resumed"})
	k.close(t, id)
	check("closed")
	if _, err := k.owner.ReopenThread(ctx, id); err != nil {
		t.Fatal(err)
	}
	check("reopened")
	if err := k.core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, k.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	k.core.Store, k.core.Machine.Store = st, st
	check("restarted")
	if err := st.Update(ctx, func(tx *store.Tx) error {
		_, _, err := k.core.again(ctx, tx, id, "s", sid, time.Now(), "conversation lost")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check("replaced")
}

func TestOutsideMarkBeforeFirstAgentID(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	id, err := k.core.StartConfined(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all},
		control.StartRequest{Scope: "s", Key: "first", Thread: "first", Input: control.Input{Text: "outside first", Outside: outsideSource}}, control.KindConversation, InDir(k.dir))
	if err != nil {
		t.Fatal(err)
	}
	var agentID string
	if err := k.core.Store.DB.QueryRow(`SELECT agent_session_id FROM sessions WHERE thread_id = ?`, int64(id)).Scan(&agentID); err != nil || agentID != "" {
		t.Fatalf("agent has an ID already: %q, %v", agentID, err)
	}
	marks, err := store.CurrentMarks(ctx, k.core.Store.DB, id)
	if err != nil || len(marks) != 1 {
		t.Fatalf("first input not marked: %v, %v", marks, err)
	}
}

func TestOutsideMarkAtSendAcceptanceMakesAProposal(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, target := proposalFixture(t)
	api := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpSend, AsksIn: asksIn, ProposeOutside: true})
	f.core.Hooks = &countHooks{}
	f.core.stateRead = func() { markOutside(t, f.core, asksIn, "") }
	proposalOf(t, api.Send(ctx, target, "race", control.Input{Text: "RACE-MARKER"}, control.Refuse))
	if strings.Contains(f.runner.Calls(), "RACE-MARKER") {
		t.Fatal("action escaped while its caller became marked")
	}
}

func TestOutsideQuotaCountsProposalsAcrossConnections(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, target := proposalFixture(t)
	markOutside(t, f.core, asksIn, "")
	caller := control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpSend, AsksIn: asksIn, ProposeOutside: true, OutsideSends: 2}
	for i := range 2 {
		proposalOf(t, f.core.As(caller).Send(ctx, target, fmt.Sprint(i), control.Input{Text: "propose"}, control.Refuse))
	}
	if err := f.core.As(caller).Send(ctx, target, "third", control.Input{Text: "refused"}, control.Refuse); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("third marked send: %v", err)
	}
	other, _ := f.running(t, "unmarked")
	caller.AsksIn, caller.Propose = other, true
	proposalOf(t, f.core.As(caller).Send(ctx, target, "unmarked", control.Input{Text: "propose"}, control.Refuse))
}

func TestOutsideWakeIsIsolatedAndFinishedToolsKeepItsMark(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	id := k.start(t, control.KindSupervisor, "own")
	sid := k.session(t, id)
	if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.IdleTimeout}); err != nil {
		t.Fatal(err)
	}
	fresh := k.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true})
	wake := "hataori-wake-first"
	if err := fresh.Send(ctx, id, wake, control.Input{Text: "outside wake", Outside: outsideSource}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	k.agentEvent(t, sid, 2, agent.Event{Kind: agent.SessionReady, SessionID: "wake-id"})
	if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.Send, Principal: "owner", Key: wake, Text: "outside wake"}); err != nil {
		t.Fatal(err)
	}
	k.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.IdleTimeout}); err != nil {
		t.Fatal(err)
	}
	marks, err := store.CurrentMarks(ctx, k.core.Store.DB, id)
	if err != nil || len(marks) != 0 {
		t.Fatalf("wake marked the set-aside conversation: %v, %v", marks, err)
	}
	var outside string
	if err := k.core.Store.DB.QueryRow(`SELECT outside FROM turns ORDER BY id DESC LIMIT 1`).Scan(&outside); err != nil || !strings.Contains(outside, "outside-message") {
		t.Fatalf("finished wake lost its mark: %q, %v", outside, err)
	}
	oldTools := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, AsksIn: id, ProposeOutside: true, ConversationKey: &wake})
	_, err = oldTools.Start(ctx, control.StartRequest{Scope: "s", Key: "late", Input: control.Input{Text: "late tool call"}})
	proposalOf(t, err)
	if err := fresh.Send(ctx, id, "hataori-wake-next", control.Input{Text: "ordinary wake"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	marks, err = store.CurrentMarks(ctx, k.core.Store.DB, id)
	if err != nil || len(marks) != 0 {
		t.Fatalf("next wake inherited a mark: %v, %v", marks, err)
	}
}

func TestOutsideMarkedActCannotChooseAnUnapprovedLaunch(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, _ := proposalFixture(t)
	id, sid := f.blocked(t, "blocked-worker", ".mcp.json")
	api := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpStart, AsksIn: asksIn, ProposeOutside: true})
	markOutside(t, f.core, asksIn, "")
	before := f.runner.Calls()
	if err := api.StartWithoutSettings(ctx, id, sid); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("marked caller chose a launch without approval: %v", err)
	}
	if f.runner.Calls() != before {
		t.Fatal("refused launch reached runner")
	}
}

func TestOutsideConcurrentCallsShareTheLastAllowance(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, target := proposalFixture(t)
	markOutside(t, f.core, asksIn, "")
	caller := control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpSend, AsksIn: asksIn, ProposeOutside: true, OutsideSends: 1}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results <- f.core.As(caller).Send(ctx, target, fmt.Sprintf("concurrent-%d", i), control.Input{Text: "proposal"}, control.Refuse)
		}(i)
	}
	wg.Wait()
	close(results)
	proposed, refused := 0, 0
	for err := range results {
		switch {
		case errors.Is(err, control.ErrProposed):
			proposed++
		case errors.Is(err, control.ErrForbidden):
			refused++
		default:
			t.Fatalf("unexpected concurrent result: %v", err)
		}
	}
	if proposed != 1 || refused != 1 {
		t.Fatalf("%d proposed and %d refused; want one of each", proposed, refused)
	}
}

func TestOutsideDeferredProposalKeepsProvenanceAndApproval(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	x.caller.ProposeOutside, x.caller.OutsideSends = true, 1
	key := "marked-wake"
	x.caller.ConversationKey = &key
	markOutside(t, x.core, x.caller.AsksIn, key)
	r := x.queue(t)
	if r.State != "proposed" || r.Proposal == 0 {
		t.Fatalf("marked deferred input escaped approval: %+v", r)
	}
	if ev := eventsOf(t, x.fixture, 10, "proposal_made"); len(ev) != 1 || !strings.Contains(ev[0], "outside-message") {
		t.Fatalf("deferred proposal omitted provenance: %v", ev)
	}
	// Restoring the unmarked main conversation must not drop the wake's mark.
	x.caller.ConversationKey = nil
	x.reconstruct()
	var handle control.RequestID
	if err := x.core.Store.DB.QueryRow(`SELECT handle FROM proposals WHERE id=?`, r.Proposal).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	approveTwice(t, x.fixture, handle)
	x.idle(t)
	x.d.DispatchOnce(ctx)
	if got := x.receipt(t, r.Number).State; got != "accepted" {
		t.Fatalf("approved marked deferred input was not accepted: %s", got)
	}
	// Deferred proposals and immediate proposals consume the same allowance.
	x.caller.ConversationKey = &key
	if err := x.api().Send(ctx, x.target, "over-quota", control.Input{Text: "another"}, control.Refuse); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("deferred proposal did not consume marked allowance: %v", err)
	}
}

func TestOutsideDeferredMarkRecheckedBeforeDispatch(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	x.caller.ProposeOutside = true
	r := x.queue(t)
	if r.State != "queued" {
		t.Fatal(r)
	}
	markOutside(t, x.core, x.caller.AsksIn, "")
	x.idle(t)
	x.d.DispatchOnce(ctx)
	if got := x.receipt(t, r.Number).State; got != "refused" || strings.Contains(x.runner.Calls(), "bounded deferred") {
		t.Fatalf("newly marked deferred input escaped approval: %s, %s", got, x.runner.Calls())
	}
}

func TestOutsideDeferredProposalRefusedAtMarkedQuota(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	x.caller.ProposeOutside, x.caller.OutsideSends = true, -1
	markOutside(t, x.core, x.caller.AsksIn, "")
	_, err := x.api().DeferredSend(ctx, control.DeferredSendRequest{Action: "queue", Target: x.target, Key: "blocked", Text: "do it"})
	if !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("marked deferred quota bypass: %v", err)
	}
	if count(t, x.core.Store, "deferred_sends") != 0 || count(t, x.core.Store, "proposals") != 0 {
		t.Fatal("refused deferred proposal left artifacts")
	}
}

func TestOutsideAcceptedKeysStayIdempotentAfterMarking(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, target := proposalFixture(t)
	api := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"},
		May: control.OpRead | control.OpSend | control.OpStart, AsksIn: asksIn, ProposeOutside: true})
	start := control.StartRequest{Scope: "s", Key: "accepted-start", Input: control.Input{Text: "one worker"}}
	id, err := api.Start(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Send(ctx, target, "accepted-send", control.Input{Text: "one instruction"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	calls := f.runner.Calls()
	threads, inbox := count(t, f.core.Store, "threads"), count(t, f.core.Store, "inbox")
	markOutside(t, f.core, asksIn, "")
	for range 2 {
		if got, err := api.Start(ctx, start); err != nil || got != id {
			t.Fatalf("accepted start changed after marking: %d, %v; want %d", got, err, id)
		}
		if err := api.Send(ctx, target, "accepted-send", control.Input{Text: "one instruction"}, control.Deliver); err != nil {
			t.Fatalf("accepted send changed after marking: %v", err)
		}
	}
	if f.runner.Calls() != calls || count(t, f.core.Store, "threads") != threads || count(t, f.core.Store, "inbox") != inbox || count(t, f.core.Store, "proposals") != 0 {
		t.Fatal("retry created work or a proposal for already accepted input")
	}
	// An unused key must still obey the mark's approval requirement.
	start.Key = "new-start"
	_, err = api.Start(ctx, start)
	proposalOf(t, err)
	proposalOf(t, api.Send(ctx, target, "new-send", control.Input{Text: "new instruction"}, control.Deliver))
	if f.runner.Calls() != calls {
		t.Fatal("new marked input escaped approval")
	}
}

func TestOutsideSendMarkBetweenPolicyAndAcceptance(t *testing.T) {
	for _, repeated := range []bool{true, false} {
		t.Run(fmt.Sprintf("accepted=%t", repeated), func(t *testing.T) {
			ctx := context.Background()
			f, _, asksIn, target := proposalFixture(t)
			api := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"},
				May: control.OpSend, AsksIn: asksIn, ProposeOutside: true})
			key := "policy-race"
			inboxKey := sendInboxKey("s", key, nil)
			var original []byte
			if repeated {
				if err := api.Send(ctx, target, key, control.Input{Text: "original input"}, control.Deliver); err != nil {
					t.Fatal(err)
				}
				if err := f.core.Store.DB.QueryRow(`SELECT data FROM inbox WHERE key=?`, inboxKey).Scan(&original); err != nil {
					t.Fatal(err)
				}
			}
			calls := f.runner.Calls()
			counts := map[string]int{}
			for _, table := range []string{"threads", "turns", "pending_inputs", "inbox", "proposals"} {
				counts[table] = count(t, f.core.Store, table)
			}
			// sendHooks runs after outsideProposal returned false. An accepted
			// key skips input hooks, but must still reach this test boundary.
			f.core.Hooks = &countHooks{}
			marked := 0
			f.core.stateRead = func() {
				marks, err := store.CurrentMarks(ctx, f.core.Store.DB, asksIn)
				if err != nil || len(marks) != 0 {
					t.Fatalf("expected unmarked initial policy: %v, %v", marks, err)
				}
				markOutside(t, f.core, asksIn, "")
				marked++
			}
			err := api.Send(ctx, target, key, control.Input{Text: "retry must not replace original"}, control.Deliver)
			if marked != 1 {
				t.Fatalf("mark boundary ran %d times", marked)
			}
			if repeated {
				if err != nil {
					t.Fatalf("accepted retry became a proposal: %v", err)
				}
				var retained []byte
				if err := f.core.Store.DB.QueryRow(`SELECT data FROM inbox WHERE key=?`, inboxKey).Scan(&retained); err != nil || string(retained) != string(original) {
					t.Fatalf("accepted identity changed: %s -> %s, %v", original, retained, err)
				}
			} else {
				proposalOf(t, err)
				counts["proposals"]++
				if data := eventsOf(t, f, asksIn, "proposal_made"); len(data) != 1 || !strings.Contains(data[0], "outside-message") {
					t.Fatalf("new-key proposal omitted provenance: %v", data)
				}
			}
			if f.runner.Calls() != calls {
				t.Fatal("race delivered duplicate or unapproved input")
			}
			for table, want := range counts {
				if got := count(t, f.core.Store, table); got != want {
					t.Errorf("%s: got %d, want %d", table, got, want)
				}
			}
		})
	}
}

// marksAtLaunch records the conversation's marks as each launch reaches the
// runner, before any agent sees the launch's text.
type marksAtLaunch struct {
	*earlierRunner
	c     *Core
	marks [][]control.OutsideText
}

func (r *marksAtLaunch) Start(ctx context.Context, l Launch) error {
	marks, err := store.CurrentMarks(ctx, r.c.Store.DB, l.Thread)
	if err != nil {
		return err
	}
	r.marks = append(r.marks, marks)
	return r.earlierRunner.Start(ctx, l)
}

// A retried failed conversation is marked by the outside text it is given,
// in the transaction that stores that text, also while it waits for a place.
func TestOutsideRetryOfAFailedConversationMarksIt(t *testing.T) {
	for _, tc := range []struct{ queued, outside bool }{{false, true}, {true, true}, {false, false}, {true, false}} {
		t.Run(fmt.Sprintf("queued=%t/outside=%t", tc.queued, tc.outside), func(t *testing.T) {
			ctx := context.Background()
			k := newKinds(t)
			sc := k.core.Scopes["s"]
			sc.ConversationsAtOnce = 1
			k.core.Scopes["s"] = sc
			r := &marksAtLaunch{earlierRunner: &earlierRunner{fakeRunner: k.runner}, c: k.core}
			k.core.Runner = r
			id := k.start(t, control.KindConversation, "resuming")
			sid := k.session(t, id)
			if _, err := k.core.Store.DB.Exec(`UPDATE sessions SET state = 'creating', first_input = json_set(first_input, '$.wake', json('true')) WHERE id = ?`, sid); err != nil {
				t.Fatal(err)
			}
			if _, err := k.core.Store.DB.Exec(`UPDATE threads SET state = 'creating' WHERE id = ?`, int64(id)); err != nil {
				t.Fatal(err)
			}
			if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "resume: conversation unavailable"}); err != nil {
				t.Fatal(err)
			}
			var blocker control.ThreadID
			if tc.queued {
				blocker = k.start(t, control.KindConversation, "blocker")
				if err := k.owner.Send(ctx, blocker, "busy", control.Input{Text: "busy"}, control.Deliver); err != nil {
					t.Fatal(err)
				}
			}
			in := control.Input{Text: "OUTSIDE-RETRY"}
			if tc.outside {
				in.Outside = outsideSource
			}
			before := len(r.launches)
			if err := k.core.RetryConversation(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}, id, "retry", in); err != nil {
				t.Fatal(err)
			}
			wantMarks := 0
			if tc.outside {
				wantMarks = 1
			}
			marks, err := store.CurrentMarks(ctx, k.core.Store.DB, id)
			if err != nil || len(marks) != wantMarks {
				t.Fatalf("marks after the retry was accepted: %v, %v", marks, err)
			}
			if tc.queued {
				if len(r.launches) != before {
					t.Fatal("retry did not wait for a place")
				}
				var raw string
				if err := k.core.Store.DB.QueryRow(`SELECT input FROM waiting_inputs WHERE thread_id = ? ORDER BY id LIMIT 1`, int64(id)).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var waiting FirstInput
				if err := json.Unmarshal([]byte(raw), &waiting); err != nil {
					t.Fatal(err)
				}
				if waiting.Text != "OUTSIDE-RETRY" || len(waiting.Outside) != wantMarks {
					t.Fatalf("waiting retry lost its sources: %+v", waiting)
				}
				bs := k.session(t, blocker)
				k.agentEvent(t, bs, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
				next, hand, err := k.core.giveNext(ctx, "s", nil)
				if err != nil || next != id || hand == nil {
					t.Fatalf("waiting retry: %d, %v", next, err)
				}
				if err := hand(); err != nil {
					t.Fatal(err)
				}
			}
			if len(r.launches) != before+1 {
				t.Fatalf("retry launches: %d, want %d", len(r.launches), before+1)
			}
			last := r.launches[len(r.launches)-1]
			if last.Input.Text != "OUTSIDE-RETRY" || len(last.Input.Outside) != wantMarks || len(r.marks[len(r.marks)-1]) != wantMarks {
				t.Fatalf("launch %+v saw marks %v", last.Input, r.marks[len(r.marks)-1])
			}
			// Under act, the retried conversation's own start and send are
			// proposals once it is marked.
			caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, AsksIn: id, ProposeOutside: true}
			other := k.start(t, control.KindConversation, "other")
			_, startErr := k.core.As(caller).Start(ctx, control.StartRequest{Scope: "s", Key: "after-start", Thread: "after-start", Input: control.Input{Text: "AFTER-START"}})
			sendErr := k.core.As(caller).Send(ctx, other, "after-send", control.Input{Text: "AFTER-SEND"}, control.Deliver)
			if !tc.outside {
				if startErr != nil || sendErr != nil {
					t.Fatalf("unmarked retry acted through proposals: %v, %v", startErr, sendErr)
				}
				return
			}
			proposalOf(t, startErr)
			proposalOf(t, sendErr)
			if strings.Contains(k.runner.Calls(), "AFTER") {
				t.Fatalf("marked action reached runner: %s", k.runner.Calls())
			}
		})
	}
}

// marksAtDeliver records the receiving thread's current marks as each
// input reaches the runner, before any agent sees its text.
type marksAtDeliver struct {
	*fakeRunner
	c     *Core
	marks [][]control.OutsideText
}

func (r *marksAtDeliver) Deliver(ctx context.Context, sid, pending int64, in control.Input) error {
	var thread control.ThreadID
	if err := r.c.Store.DB.QueryRowContext(ctx, `SELECT thread_id FROM sessions WHERE id = ?`, sid).Scan(&thread); err != nil {
		return err
	}
	marks, err := store.CurrentMarks(ctx, r.c.Store.DB, thread)
	if err != nil {
		return err
	}
	r.marks = append(r.marks, marks)
	return r.fakeRunner.Deliver(ctx, sid, pending, in)
}

// proposalHandle is the handle of the only open proposal in thread asksIn.
func proposalHandle(t *testing.T, f *fixture, asksIn control.ThreadID) control.RequestID {
	t.Helper()
	d, err := f.owner.Thread(context.Background(), asksIn, 0, 0)
	if err != nil || len(d.Requests) != 1 {
		t.Fatalf("requests: %+v, %v", d.Requests, err)
	}
	return d.Requests[0].ID
}

// pendingContext is the context stored with the last input for thread id.
func pendingContext(t *testing.T, f *fixture, id control.ThreadID) string {
	t.Helper()
	var context string
	if err := f.core.Store.DB.QueryRow(`SELECT p.context FROM pending_inputs p JOIN sessions s ON s.id = p.session_id
		WHERE s.thread_id = ? ORDER BY p.id DESC LIMIT 1`, int64(id)).Scan(&context); err != nil {
		t.Fatal(err)
	}
	return context
}

// An approved start proposal of a marked conversation starts a worker whose
// own conversation carries the marks stored with the proposal, also when it
// is approved after the core was reopened on the same store, and whose
// first input begins with their outside line (#2906).
func TestOutsideApprovedStartMarksTheWorker(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, _ := proposalFixture(t)
	// Only the wake's conversation is marked: the asker's current one is
	// not, so the marks can come only from what the proposal stored.
	wake := "marked-wake"
	markOutside(t, f.core, asksIn, wake)
	proposer := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpStart,
		AsksIn: asksIn, Mark: "supervisor", RefuseBusy: true, ProposeOutside: true, ConversationKey: &wake})
	_, err := proposer.Start(ctx, control.StartRequest{Key: "marked-start", Scope: "s", Repo: "repo", Input: control.Input{Text: "build it"}})
	proposalOf(t, err)
	if marks, err := store.CurrentMarks(ctx, f.core.Store.DB, asksIn); err != nil || len(marks) != 0 {
		t.Fatalf("the asker's current conversation is marked: %v, %v", marks, err)
	}
	req := proposalHandle(t, f, asksIn)
	if err := f.core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.core.Store, f.core.Machine.Store = st, st
	approveTwice(t, f, req)
	var worker control.ThreadID
	if err := st.DB.QueryRow(`SELECT target FROM proposals WHERE handle = ? AND state = 'run'`, req).Scan(&worker); err != nil {
		t.Fatalf("the approved start did not run: %v", err)
	}
	marks, err := store.ConversationMarks(ctx, st.DB, worker, "")
	if err != nil || !reflect.DeepEqual(marks, outsideSource) {
		t.Fatalf("the worker's own conversation: %v, %v; want %v", marks, err, outsideSource)
	}
	var raw string
	if err := st.DB.QueryRow(`SELECT first_input FROM sessions WHERE thread_id = ? ORDER BY id LIMIT 1`, int64(worker)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var first FirstInput
	if err := json.Unmarshal([]byte(raw), &first); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first.Context, store.OutsideLine(outsideSource)+"\n") || !strings.HasSuffix(first.Text, "build it") {
		t.Fatalf("the worker's first input: %+v", first)
	}
}

// An approved send proposal of a marked conversation marks the idle
// worker's current conversation before its agent gets the text, and a later
// clean send leaves the marks in place (#2906).
func TestOutsideApprovedSendMarksTheWorker(t *testing.T) {
	ctx := context.Background()
	f, _, asksIn, target := proposalFixture(t)
	r := &marksAtDeliver{fakeRunner: f.runner, c: f.core}
	f.core.Runner = r
	// As for the start: only the proposing wake's conversation is marked.
	wake := "marked-wake"
	markOutside(t, f.core, asksIn, wake)
	proposer := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpSend,
		AsksIn: asksIn, Mark: "supervisor", RefuseBusy: true, ProposeOutside: true, ConversationKey: &wake})
	proposalOf(t, proposer.Send(ctx, target, "marked-send", control.Input{Text: "do it"}, control.Refuse))
	approveTwice(t, f, proposalHandle(t, f, asksIn))
	if len(r.marks) != 1 || !reflect.DeepEqual(r.marks[0], outsideSource) {
		t.Fatalf("marks as the approved send reached the runner: %v", r.marks)
	}
	if got := pendingContext(t, f, target); !strings.HasPrefix(got, store.OutsideLine(outsideSource)+"\n") {
		t.Fatalf("the approved send's input does not begin with the outside line: %q", got)
	}
	sid, _, err := f.core.current(ctx, f.core.Store.DB, target)
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	if err := f.owner.Send(ctx, target, "clean", control.Input{Text: "clean"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	d, err := f.owner.Thread(ctx, target, 0, 0)
	if err != nil || !reflect.DeepEqual(d.Outside, outsideSource) {
		t.Fatalf("the worker's Outside after a clean send: %v, %v", d.Outside, err)
	}
}

// An approved deferred instruction of a marked conversation marks the
// worker's conversation once it is dispatched (#2906).
func TestOutsideApprovedDeferredMarksTheWorker(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	key := "marked-wake"
	x.caller.ConversationKey = &key
	markOutside(t, x.core, x.caller.AsksIn, key)
	r := x.queue(t)
	if r.State != "proposed" {
		t.Fatalf("marked deferred input escaped approval: %+v", r)
	}
	x.caller.ConversationKey = nil
	x.reconstruct()
	var handle control.RequestID
	if err := x.core.Store.DB.QueryRow(`SELECT handle FROM proposals WHERE id=?`, r.Proposal).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	if marks, err := store.CurrentMarks(ctx, x.core.Store.DB, x.target); err != nil || len(marks) != 0 {
		t.Fatalf("the worker is marked before the approval: %v, %v", marks, err)
	}
	approveTwice(t, x.fixture, handle)
	x.idle(t)
	x.d.DispatchOnce(ctx)
	if got := x.receipt(t, r.Number).State; got != "accepted" {
		t.Fatalf("approved deferred input: %s", got)
	}
	marks, err := store.CurrentMarks(ctx, x.core.Store.DB, x.target)
	if err != nil || !reflect.DeepEqual(marks, outsideSource) {
		t.Fatalf("the worker after the dispatch: %v, %v; want %v", marks, err, outsideSource)
	}
	if got := pendingContext(t, x.fixture, x.target); !strings.HasPrefix(got, store.OutsideLine(outsideSource)+"\n") {
		t.Fatalf("the deferred input does not begin with the outside line: %q", got)
	}
}

// An approved proposal of an unmarked conversation, and a refused one of a
// marked conversation, leave the worker unmarked (#2906).
func TestOutsideUnmarkedOrRefusedProposalLeavesTheWorkerUnmarked(t *testing.T) {
	ctx := context.Background()
	unmarked := func(t *testing.T, f *fixture, id control.ThreadID) {
		t.Helper()
		var n int
		if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM conversation_marks WHERE thread_id = ?`, int64(id)).Scan(&n); err != nil || n != 0 {
			t.Fatalf("thread %d has %d marks, %v", id, n, err)
		}
		var contexts string
		if err := f.core.Store.DB.QueryRow(`SELECT coalesce(group_concat(p.context, ''), '') || coalesce((SELECT group_concat(first_input, '') FROM sessions WHERE thread_id = ?), '')
			FROM pending_inputs p JOIN sessions s ON s.id = p.session_id WHERE s.thread_id = ?`, int64(id), int64(id)).Scan(&contexts); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(contexts, "marked by outside text") {
			t.Fatalf("thread %d was given an outside line: %s", id, contexts)
		}
	}
	t.Run("unmarked", func(t *testing.T) {
		f, proposer, asksIn, target := proposalFixture(t)
		proposalOf(t, proposer.Send(ctx, target, "send", control.Input{Text: "do it"}, control.Refuse))
		approveTwice(t, f, proposalHandle(t, f, asksIn))
		if !strings.Contains(f.runner.Calls(), "do it") {
			t.Fatalf("the approved send did not run: %s", f.runner.Calls())
		}
		unmarked(t, f, target)
		_, err := proposer.Start(ctx, control.StartRequest{Key: "start", Scope: "s", Repo: "repo", Input: control.Input{Text: "build it"}})
		proposalOf(t, err)
		req := proposalHandle(t, f, asksIn)
		approveTwice(t, f, req)
		var worker control.ThreadID
		if err := f.core.Store.DB.QueryRow(`SELECT target FROM proposals WHERE handle = ? AND state = 'run'`, req).Scan(&worker); err != nil {
			t.Fatalf("the approved start did not run: %v", err)
		}
		unmarked(t, f, worker)
	})
	t.Run("refused", func(t *testing.T) {
		f, proposer, asksIn, target := proposalFixture(t)
		markOutside(t, f.core, asksIn, "")
		proposalOf(t, proposer.Send(ctx, target, "send", control.Input{Text: "do it"}, control.Refuse))
		if err := f.owner.Answer(ctx, proposalHandle(t, f, asksIn), control.Answer{Choices: []string{"refuse"}}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(f.runner.Calls(), "do it") {
			t.Fatalf("the refused send ran: %s", f.runner.Calls())
		}
		unmarked(t, f, target)
	})
}

// A start whose input marks its conversation and that waits for a machine
// keeps the outside line in the first input its later launch reads.
func TestOutsideStartWaitingForPlacementKeepsTheOutsideLine(t *testing.T) {
	f, _, _, available := placementFixture(t)
	*available = false
	id, err := f.owner.Start(context.Background(), control.StartRequest{Scope: "s", Thread: "waits", Key: "waits",
		Input: control.Input{Text: "outside first", Outside: outsideSource}})
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := f.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE thread_id = ?`, int64(id)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var first FirstInput
	if err := json.Unmarshal([]byte(raw), &first); err != nil {
		t.Fatal(err)
	}
	if first.Text != "outside first" || !strings.HasPrefix(first.Context, store.OutsideLine(outsideSource)+"\n") {
		t.Fatalf("the waiting start's first input: %+v", first)
	}
}
