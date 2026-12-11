package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

type retiringSelectionRunner struct {
	*fakeRunner
	blocked bool
	retired []int64
	started []Launch
}

func (r *retiringSelectionRunner) Retire(ctx context.Context, sid int64) error {
	r.retired = append(r.retired, sid)
	if r.blocked {
		return errors.New("old host or follower not ended")
	}
	return r.Shut(ctx, sid, "fresh selection")
}
func (r *retiringSelectionRunner) Start(ctx context.Context, l Launch) error {
	r.started = append(r.started, l)
	return r.fakeRunner.Start(ctx, l)
}
func (r *retiringSelectionRunner) Earlier(context.Context, interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, control.ThreadID) (string, error) {
	return "earlier scope context\n", nil
}

func TestFreshSelectionRetiresOldIdentityBeforeRecoveryLaunch(t *testing.T) {
	checkFreshRecovery(t, false)
}
func TestFreshSelectionRetriesAcceptedInputWithoutReselecting(t *testing.T) {
	checkFreshRecovery(t, true)
}

func checkFreshRecovery(t *testing.T, sameDaemon bool) {
	t.Helper()
	k := newTalks(t, 2)
	id := k.kind(t, control.KindSupervisor, "own")
	k.ready(t, id)
	k.ends(t, id)
	k.sleeps(t, id)
	old := k.session(t, id)
	r := &retiringSelectionRunner{fakeRunner: k.runner, blocked: true}
	k.core.Runner = r
	selections := 0
	k.core.SelectFresh = func(context.Context, *store.Tx, control.ThreadID, int64, string) (*FreshSelection, error) {
		return &FreshSelection{Agent: "other", Model: "other-model", Effort: "low", Selected: func(int64) error { selections++; return nil }}, nil
	}
	k.core.Hooks = changingQuestionHooks{run: func(c control.HookCall) control.HookResult {
		return control.HookResult{Text: c.Text, Before: "plugin prefix", After: "plugin suffix"}
	}}
	fresh := k.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true})
	err := fresh.Send(context.Background(), id, "wake", control.Input{Text: "digest", Before: "plugin prefix", After: "plugin suffix"}, control.Refuse)
	if !errors.Is(err, ErrPlacementWait) {
		t.Fatalf("unconfirmed old host: %v", err)
	}
	next := k.session(t, id)
	if next == old || len(r.started) != 0 || len(r.retired) != 1 || r.retired[0] != old {
		t.Fatalf("old=%d next=%d starts=%v retired=%v", old, next, r.started, r.retired)
	}
	var raw string
	if err := k.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=?`, next).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var first FirstInput
	if err := json.Unmarshal([]byte(raw), &first); err != nil {
		t.Fatal(err)
	}
	if first.PreviousSession != old || first.Wake || first.AcceptedOperation != control.OpSend || first.Principal != "owner" || first.Key != "wake" || first.Text != "digest" || first.Before != "plugin prefix" || first.After != "plugin suffix" || first.Context != "earlier scope context\n" {
		t.Fatalf("first input lost provenance: %+v", first)
	}
	// The key is already bound to this pending session. Replaying it does
	// not select again or bypass the unconfirmed end.
	if err := fresh.Send(context.Background(), id, "wake", control.Input{Text: "digest"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if selections != 1 || len(r.started) != 0 {
		t.Fatalf("replay: selections=%d starts=%v", selections, r.started)
	}
	r.blocked = false
	if sameDaemon {
		if err := k.core.RecoverFresh(context.Background(), "s", "wake"); err != nil {
			t.Fatal(err)
		}
	} else if err := k.core.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(r.retired) != 2 || r.retired[1] != old || len(r.started) != 1 {
		t.Fatalf("recovery lost old identity: retired=%v starts=%v", r.retired, r.started)
	}
	l := r.started[0]
	if l.Session != next || l.Agent != "other" || l.Thread != id || l.AcceptedOperation != control.OpSend || l.Context != first.Context || l.Input.Before != first.Before || l.Input.After != first.After {
		t.Fatalf("wrong recovered launch: %+v", l)
	}
}

func TestFreshSelectionDoesNotEscapeBusyAndAdmissionGates(t *testing.T) {
	for _, blocked := range []string{"running", "capacity", "placement", "ordinary caller", "not fresh", "unbound stop", "stale stop"} {
		t.Run(blocked, func(t *testing.T) {
			k := newTalks(t, 1)
			kind := control.KindSupervisor
			if blocked == "capacity" {
				kind = control.KindConversation
			}
			id := k.kind(t, kind, "own")
			k.ready(t, id)
			if blocked != "running" {
				k.ends(t, id)
				k.sleeps(t, id)
			}
			if blocked == "capacity" {
				k.runs(t, "busy-conversation")
			}
			if blocked == "placement" {
				if _, err := k.core.Store.DB.Exec(`INSERT INTO pending_placements(thread_id,agent,data,reason,created_at) VALUES(?, 'fake', '{}','waiting',1)`, int64(id)); err != nil {
					t.Fatal(err)
				}
			}
			if blocked == "unbound stop" || blocked == "stale stop" {
				if _, err := k.core.Store.DB.Exec(`INSERT INTO supervisor_stops(scope,thread,pos,until,known,active) VALUES('s',?,42,9999999999999,1,1)`, int64(id)); err != nil {
					t.Fatal(err)
				}
			}
			old := k.session(t, id)
			selected := 0
			k.core.SelectFresh = func(ctx context.Context, tx *store.Tx, _ control.ThreadID, _ int64, _ string) (*FreshSelection, error) {
				// Even a preview's writes must roll back with admission.
				if _, err := tx.ExecContext(ctx, `INSERT INTO supervisor_fallbacks(scope,thread,state) VALUES('s',?,'candidate')`, int64(id)); err != nil {
					return nil, err
				}
				var stopPos uint64
				if blocked == "stale stop" {
					stopPos = 41
				}
				return &FreshSelection{Agent: "other", StopPos: stopPos, Selected: func(int64) error { selected++; return nil }}, nil
			}
			caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: blocked != "ordinary caller"}
			api := k.core.AsFresh(caller)
			if blocked == "not fresh" {
				api = k.core.As(caller)
			}
			err := api.Send(context.Background(), id, "wake", control.Input{Text: "digest"}, control.Refuse)
			if blocked == "ordinary caller" || blocked == "not fresh" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrBusy) {
				t.Fatalf("gate did not refuse: %v", err)
			}
			var candidates int
			if err := k.core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_fallbacks`).Scan(&candidates); err != nil {
				t.Fatal(err)
			}
			if selected != 0 || candidates != 0 || k.session(t, id) != old {
				t.Fatalf("gate switched: selections=%d candidates=%d", selected, candidates)
			}
		})
	}
}

// A wake's outside sources mark the conversation a newly selected agent
// starts with, in the transaction that accepts the wake and before the
// agent is launched. That conversation carries the earlier context and is
// not set aside, so it keeps the thread's earlier marks too (#1909).
func TestFreshSelectionMarksTheSelectedConversation(t *testing.T) {
	earlier := control.OutsideText{Kind: "message", ID: "earlier"}
	wake := control.OutsideText{Kind: "web", ID: "https://example.invalid/held"}
	for _, tc := range []struct {
		name          string
		before, given []control.OutsideText
		want          []control.OutsideText
		refused       bool
	}{
		{name: "marked", given: []control.OutsideText{wake}, want: []control.OutsideText{wake}},
		{name: "marked with earlier marks", before: []control.OutsideText{earlier}, given: []control.OutsideText{wake}, want: []control.OutsideText{earlier, wake}},
		{name: "earlier marks only", before: []control.OutsideText{earlier}, want: []control.OutsideText{earlier}},
		{name: "unmarked"},
		{name: "invalid source", given: []control.OutsideText{wake, {}}, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			k := newTalks(t, 2)
			id := k.kind(t, control.KindSupervisor, "own")
			k.ready(t, id)
			k.ends(t, id)
			k.sleeps(t, id)
			old := k.session(t, id)
			if len(tc.before) != 0 {
				if err := k.core.Store.Update(ctx, func(tx *store.Tx) error {
					return store.MarkConversation(ctx, tx, id, "", tc.before)
				}); err != nil {
					t.Fatal(err)
				}
			}
			r := &retiringSelectionRunner{fakeRunner: k.runner}
			k.core.Runner = r
			var selectedMarks []control.OutsideText
			k.core.SelectFresh = func(_ context.Context, tx *store.Tx, _ control.ThreadID, _ int64, _ string) (*FreshSelection, error) {
				return &FreshSelection{Agent: "other", Selected: func(int64) error {
					// The marks are bound in the accepting transaction,
					// before the selection's receipt.
					var err error
					selectedMarks, err = store.ConversationMarks(ctx, tx, id, "")
					return err
				}}, nil
			}
			fresh := k.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true})
			err := fresh.Send(ctx, id, "wake", control.Input{Text: "digest", Outside: tc.given}, control.Refuse)
			if tc.refused {
				if err == nil {
					t.Fatal("invalid outside source accepted")
				}
				marks, err := store.ConversationMarks(ctx, k.core.Store.DB, id, "")
				if err != nil || len(marks) != len(tc.before) || k.session(t, id) != old || len(r.started) != 0 {
					t.Fatalf("refused selection left marks=%v (%v) session=%d starts=%v", marks, err, k.session(t, id), r.started)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			next := k.session(t, id)
			if next == old || len(r.started) != 1 || r.started[0].Session != next {
				t.Fatalf("no selected launch: old=%d next=%d starts=%+v", old, next, r.started)
			}
			if !slices.Equal(selectedMarks, tc.want) {
				t.Fatalf("marks at the selection's receipt %v, want %v", selectedMarks, tc.want)
			}
			var key, raw string
			if err := k.core.Store.DB.QueryRow(`SELECT outside_key, first_input FROM sessions WHERE id=?`, next).Scan(&key, &raw); err != nil {
				t.Fatal(err)
			}
			if key != "" {
				t.Fatalf("selected conversation key %q, want the thread's", key)
			}
			var first FirstInput
			if err := json.Unmarshal([]byte(raw), &first); err != nil {
				t.Fatal(err)
			}
			wantContext := "earlier scope context\n"
			if len(tc.want) != 0 {
				wantContext = store.OutsideLine(tc.want) + "\n" + wantContext
			}
			if first.Context != wantContext || r.started[0].Context != wantContext {
				t.Fatalf("first input context %q, launch context %q, want %q", first.Context, r.started[0].Context, wantContext)
			}
			current, err := store.CurrentMarks(ctx, k.core.Store.DB, id)
			if err != nil || !slices.Equal(current, tc.want) {
				t.Fatalf("current marks %v (%v), want %v", current, err, tc.want)
			}
		})
	}
}
