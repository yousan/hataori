package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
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
				held, err := f.core.limitHeldTx(ctx, tx, tc.scope, id, control.Caller{Principal: "owner", NoAnswer: tc.noAnswer}, in)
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
