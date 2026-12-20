package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func TestScopeLimitHoldsOnlySupervisorAndConversationInputs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		kind     control.ThreadKind
		scope    string
		noAnswer bool
		wantHeld bool
		wantBusy bool
	}{
		{"own", control.KindSupervisor, "s", false, true, false},
		{"conversation", control.KindConversation, "s", false, true, false},
		{"waker", control.KindConversation, "s", true, false, true},
		{"worker", control.KindOrdinary, "s", false, false, false},
		{"lookup", control.KindLookup, "s", false, false, false},
		{"other scope", control.KindConversation, "other", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, fakeOwner{key: "new"})
			id, _ := f.running(t, "target")
			err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
				if _, err := tx.ExecContext(ctx, `UPDATE threads SET kind = ?, scope = ? WHERE id = ?`, string(tc.kind), tc.scope, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('s', ?, 1, 9999999999999, 1, 1)`, id); err != nil {
					return err
				}
				in := control.Input{Text: "retained human text", Files: []control.InputFile{{Name: "held.txt", Reason: "fixture unavailable"}}}
				held, err := f.core.limitHeldTx(ctx, tx, tc.scope, id, control.Caller{Principal: "owner", NoAnswer: tc.noAnswer}, in, 0)
				if held != tc.wantHeld || errors.Is(err, ErrBusy) != tc.wantBusy {
					t.Fatalf("held=%v err=%v", held, err)
				}
				if tc.wantBusy {
					return nil
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			var n int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_held`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if (n == 1) != tc.wantHeld {
				t.Fatalf("held rows=%d", n)
			}
			if tc.wantHeld {
				var text string
				if err := f.core.Store.DB.QueryRow(`SELECT text FROM supervisor_held`).Scan(&text); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(text, `Attachment "held.txt" skipped: fixture unavailable`) {
					t.Fatalf("lost files: %q", text)
				}
			}
		})
	}
}

// A home reader can reach Send before the scope reader stores the stop.
// Its refusal must use all same-scope conversational failures, without
// reviving an event the scope reader has already consumed.
func TestScopeLimitUnreadConversationFailure(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "new"})
	origin, sid := f.running(t, "origin")
	target, _ := f.running(t, "target")
	if _, err := f.core.Store.DB.Exec(`UPDATE threads SET kind = 'conversation' WHERE id IN (?, ?)`, origin, target); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_wakes (scope, pos) VALUES ('s', 0)`); err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: "limit"})
	check := func(want bool) {
		t.Helper()
		if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
			stopped, err := limitStoppedTx(ctx, tx, "s", target)
			if err == nil && stopped != want {
				t.Fatalf("stopped=%v, want %v", stopped, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	if _, err := f.core.Store.DB.Exec(`UPDATE supervisor_wakes SET pos = (SELECT max(pos) FROM events)`); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestScopeLimitDoesNotAuthorizeHeldInput(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "new"})
	id, _ := f.running(t, "target")
	if _, err := f.core.Store.DB.Exec(`UPDATE threads SET kind='conversation' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_stops (scope,thread,pos,until,known,active) VALUES ('s',?,1,9999999999999,1,1)`, id); err != nil {
		t.Fatal(err)
	}
	before := f.runner.Calls()
	for _, tc := range []struct {
		caller control.Caller
		want   error
	}{
		{control.Caller{From: "chat:guest", Scopes: []string{"s"}, May: control.OpSend}, control.ErrForbidden},
		{control.Caller{Principal: "owner", Scopes: []string{"other"}, May: control.OpSend}, ErrNotFound},
		{control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead}, control.ErrForbidden},
	} {
		if err := f.core.As(tc.caller).Send(ctx, id, "refused", control.Input{Text: "unauthorized"}, control.Refuse); !errors.Is(err, tc.want) {
			t.Fatalf("caller %+v: %v, want %v", tc.caller, err, tc.want)
		}
	}
	var held int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_held`).Scan(&held); err != nil {
		t.Fatal(err)
	}
	if held != 0 || f.runner.Calls() != before {
		t.Fatal("refused input was retained or delivered")
	}
}

// The scope owner releases on completion, not on another kind of failure.
// Send and home readers must agree while that owner has not read the interval.
func TestScopeLimitUnreadFailureOrdering(t *testing.T) {
	for _, tc := range []struct {
		name, firstKind, firstScope, laterKind, laterScope, outcome, reason string
		consumed, released, afterFailure, want                              bool
	}{
		{name: "later API failure", outcome: "failure", reason: "api", want: true},
		{name: "later blocked turn", outcome: "blocked", want: true},
		{name: "own failure then conversation failure", firstKind: "supervisor", outcome: "failure", reason: "api", want: true},
		{name: "conversation failure then own failure", laterKind: "supervisor", outcome: "failure", reason: "api", want: true},
		{name: "valid completion", outcome: "completion"},
		{name: "completion then unrelated failure", outcome: "completion", afterFailure: true},
		{name: "own completion", laterKind: "supervisor", outcome: "completion"},
		{name: "other scope completion", laterScope: "other", outcome: "completion", want: true},
		{name: "ordinary completion", laterKind: "ordinary", outcome: "completion", want: true},
		{name: "lookup completion", laterKind: "lookup", outcome: "completion", want: true},
		{name: "other scope limit", firstScope: "other", outcome: "failure", reason: "api"},
		{name: "ordinary limit", firstKind: "ordinary", outcome: "failure", reason: "api"},
		{name: "lookup limit", firstKind: "lookup", outcome: "failure", reason: "api"},
		{name: "consumed limit", outcome: "failure", reason: "api", consumed: true},
		{name: "released limit", outcome: "failure", reason: "api", released: true},
		{name: "newer limit", outcome: "failure", reason: "limit", consumed: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, fakeOwner{key: "new"})
			origin, sid := f.running(t, "origin")
			later, laterSID := f.running(t, "later")
			target, targetSID := f.running(t, "target")
			set := func(id control.ThreadID, kind, scope string) {
				if kind == "" {
					kind = "conversation"
				}
				if scope == "" {
					scope = "s"
				}
				if _, err := f.core.Store.DB.Exec(`UPDATE threads SET kind=?, scope=? WHERE id=?`, kind, scope, id); err != nil {
					t.Fatal(err)
				}
			}
			set(origin, tc.firstKind, tc.firstScope)
			set(later, tc.laterKind, tc.laterScope)
			set(target, "", "")
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: "limit"})
			var first int64
			if err := f.core.Store.DB.QueryRow(`SELECT max(pos) FROM events`).Scan(&first); err != nil {
				t.Fatal(err)
			}
			read := int64(0)
			if tc.consumed {
				read = first
			}
			if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_wakes(scope,pos) VALUES('s',?)`, read); err != nil {
				t.Fatal(err)
			}
			if tc.released {
				if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_stops(scope,thread,pos,until,known,active) VALUES('s',?,?,0,0,0)`, origin, first); err != nil {
					t.Fatal(err)
				}
			}
			status := agent.Failed
			if tc.outcome == "completion" {
				status = agent.Completed
			}
			f.agentEvent(t, laterSID, 2, agent.Event{Kind: agent.TurnEnded, Status: status, Reason: agent.Reason(tc.reason)})
			if tc.afterFailure {
				f.agentEvent(t, targetSID, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: "api"})
			}
			if tc.outcome == "blocked" {
				// A blocked control turn is not a provider completion.
				if _, err := f.core.Store.DB.Exec(`UPDATE events SET data=json_set(data,'$.outcome','blocked') WHERE kind='turn_ended' AND thread_id=?`, later); err != nil {
					t.Fatal(err)
				}
			}
			stopped, err := f.core.SupervisorLimitStopped(ctx, "s", target)
			if err != nil || stopped != tc.want {
				t.Fatalf("home barrier=%v, %v; want %v", stopped, err, tc.want)
			}
			in := control.Input{Text: "retained", Files: []control.InputFile{{Name: "held.txt", Reason: "unavailable"}}}
			if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
				held, err := f.core.limitHeldTx(ctx, tx, "s", target, control.Caller{Principal: "owner"}, in, 0)
				if err != nil || held != tc.want {
					t.Fatalf("human held=%v, %v; want %v", held, err, tc.want)
				}
				_, err = f.core.limitHeldTx(ctx, tx, "s", target, control.Caller{Principal: "owner", NoAnswer: true}, in, 0)
				if errors.Is(err, ErrBusy) != tc.want {
					t.Fatalf("wake refusal=%v; want busy=%v", err, tc.want)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var count int
			var text string
			if err := f.core.Store.DB.QueryRow(`SELECT count(*),coalesce(max(text),'') FROM supervisor_held`).Scan(&count, &text); err != nil {
				t.Fatal(err)
			}
			if tc.want && (count != 1 || text != in.Text+control.FileLines(in.Files)) || !tc.want && count != 0 {
				t.Fatalf("held rows=%d text=%q", count, text)
			}
		})
	}
}

// A typed answer to the open question of a supervisor or conversation thread
// is handled as Answer handles it while another thread's usage limit stops
// the scope: delivered as the answer, not kept as a held message that leaves
// the question open and the thread waiting, which no wake reaches (#2030).
func TestScopeLimitTypedAnswerDeliveredAsAnswer(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		for _, via := range []string{"send", "answer"} {
			t.Run(string(kind)+"/"+via, func(t *testing.T) {
				ctx := context.Background()
				f := newFixture(t, fakeOwner{key: "new"})
				other, _ := f.running(t, "other")
				id, sid := f.running(t, "target")
				if _, err := f.core.Store.DB.Exec(`UPDATE threads SET kind = ?, scope = 's' WHERE id = ?`, string(kind), id); err != nil {
					t.Fatal(err)
				}
				if _, err := f.core.Store.DB.Exec(`UPDATE threads SET kind = 'conversation' WHERE id = ?`, other); err != nil {
					t.Fatal(err)
				}
				f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "which branch?"}})
				if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('s', ?, 1, 9999999999999, 1, 1)`, other); err != nil {
					t.Fatal(err)
				}
				if got := f.threadState(t, id); got != control.Waiting {
					t.Fatalf("state before the answer: %v", got)
				}
				var err error
				if via == "send" {
					err = f.owner.Send(ctx, id, "typed", control.Input{Text: "main please"}, control.Deliver)
				} else {
					err = f.owner.Answer(ctx, session.RequestHandle(sid, "q1"), control.Answer{Text: "main please"})
				}
				if err != nil {
					t.Fatal(err)
				}
				var held int
				var request string
				if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_held`).Scan(&held); err != nil {
					t.Fatal(err)
				}
				if err := f.core.Store.DB.QueryRow(`SELECT state FROM requests WHERE session_id = ? AND request = 'q1'`, sid).Scan(&request); err != nil {
					t.Fatal(err)
				}
				state := f.threadState(t, id)
				if held != 0 || request == "open" || state == control.Waiting || !strings.Contains(f.runner.Calls(), "answer q1") {
					t.Fatalf("held=%d request=%s state=%v runner=%q", held, request, state, f.runner.Calls())
				}
			})
		}
	}
}

// A held message in the own thread or a conversation keeps a durable
// boundary of its thread for the loop guard, past the delivery that clears
// the message (#1852, #3013).
func TestHeldLoopResetsKeepEveryWriteBoundary(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		t.Run(string(kind), func(t *testing.T) { heldLoopResetBoundaries(t, kind) })
	}
}

func heldLoopResetBoundaries(t *testing.T, kind control.ThreadKind) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "new"})
	id, _ := f.running(t, "held-"+string(kind))
	if _, err := f.core.Store.DB.Exec(`UPDATE threads SET kind=? WHERE id=?`, string(kind), id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_stops(scope,thread,pos,until,known,active) VALUES('s',?,1,9999999999999,1,1)`, id); err != nil {
		t.Fatal(err)
	}
	hold := func() {
		t.Helper()
		if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
			held, err := f.core.limitHeldTx(ctx, tx, "s", id, control.Caller{Principal: "owner"}, control.Input{Text: "held"}, 0)
			if err == nil && !held {
				t.Fatal("message was not held")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	var first uint64
	if err := f.core.Store.DB.QueryRow(`SELECT max(pos) FROM events`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	hold()
	hold() // identical event boundary is idempotent, despite separate payloads
	if _, err := f.core.Store.DB.Exec(`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('s','',?,0,'state','{"from":"running","to":"idle"}')`, id); err != nil {
		t.Fatal(err)
	}
	hold()
	var n int
	var earliest, latest uint64
	if err := f.core.Store.DB.QueryRow(`SELECT count(*),min(pos),max(pos) FROM supervisor_held_resets WHERE scope='s' AND thread=?`, id).Scan(&n, &earliest, &latest); err != nil || n != 2 || earliest != first || latest <= first {
		t.Fatalf("boundaries: count=%d min=%d max=%d err=%v", n, earliest, latest, err)
	}
	if _, err := f.core.Store.DB.Exec(`DELETE FROM supervisor_held`); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_held_resets WHERE scope='s' AND thread=?`, id).Scan(&n); err != nil || n != 2 {
		t.Fatalf("clearing delivered payloads erased reset history: %d %v", n, err)
	}
}
