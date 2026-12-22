package core

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func TestCloseBlockedStartAuthority(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		caller control.Caller
		want   error
	}{
		{"owner", control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose}, nil},
		{"member", control.Caller{Principal: "member", Scopes: []string{"s"}, May: control.OpClose}, nil},
		{"proposal close retains ordinary authority", control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose, Propose: true}, nil},
		{"close grant", control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose, Limit: &control.Limit{Operations: []string{"Close"}}}, nil},
		{"no operation", control.Caller{Principal: "owner", Scopes: []string{"s"}}, control.ErrForbidden},
		{"other scope", control.Caller{Principal: "owner", Scopes: []string{"elsewhere"}, May: control.OpClose}, ErrNotFound},
		{"outsider", control.Caller{Principal: "outsider", Scopes: []string{"s"}, May: control.OpClose}, control.ErrForbidden},
		{"guest", control.Caller{From: "chat:unknown", Scopes: []string{"s"}, May: control.OpClose}, control.ErrForbidden},
		{"wrong grant", control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose, Limit: &control.Limit{Operations: []string{"CloseBlockedStart"}}}, control.ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			f.core.People = people.New([]people.Person{{Name: "owner"}, {Name: "member"}, {Name: "outsider"}}, "owner", map[string][]string{"s": {"member"}})
			id, sid := f.blocked(t, "blocked", ".agent/settings.json")
			events, calls := count(t, f.core.Store, "events"), f.runner.Calls()
			a := f.core.As(tc.caller).(control.BlockedStartCloser)
			err := a.CloseBlockedStart(ctx, id, sid)
			if !errors.Is(err, tc.want) {
				t.Fatalf("close: %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if f.threadState(t, id) != control.Failed || count(t, f.core.Store, "events") != events || f.runner.Calls() != calls {
					t.Fatal("refused choice changed the thread or stopped its runner")
				}
				return
			}
			if f.threadState(t, id) != control.Closed || f.runner.Calls() != calls+"; shut" {
				t.Fatal("accepted choice did not close exactly once")
			}
			evs, err := f.owner.ThreadEvents(ctx, id, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			wantChosen(t, evs, map[string]any{"session": float64(sid), "choice": "closed", "principal": string(tc.caller.Principal)})
			events = count(t, f.core.Store, "events")
			calls = f.runner.Calls()
			if err := a.CloseBlockedStart(ctx, id, sid); !errors.Is(err, session.ErrRefused) {
				t.Fatalf("repeated choice: %v", err)
			}
			if count(t, f.core.Store, "events") != events || f.runner.Calls() != calls {
				t.Fatal("repeated choice changed something")
			}
		})
	}
}

func TestCloseBlockedStartEligibility(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"zero", "wrong session", "creating", "idle", "running", "no trust", "timeout", "replacement failed", "replacement idle", "replacement blocked"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			var id control.ThreadID
			var sid int64
			switch mode {
			case "idle":
				id, sid = f.idle(t, "t")
			case "running":
				id, sid = f.running(t, "t")
			case "creating", "timeout":
				var err error
				id, err = f.owner.Start(ctx, control.StartRequest{Key: "t", Scope: "s", Thread: "t", Input: control.Input{Text: "go"}})
				if err != nil {
					t.Fatal(err)
				}
				sid, _, err = f.core.current(ctx, f.core.Store.DB, id)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "timeout" {
					if err = f.core.Machine.Apply(ctx, sid, session.Input{Kind: session.StartTimeout}); err != nil {
						t.Fatal(err)
					}
				}
			case "no trust":
				id, sid = f.blocked(t, "t")
			default:
				id, sid = f.blocked(t, "t", ".agent/settings.json")
			}
			if mode == "zero" {
				sid = 0
			}
			if mode == "wrong session" {
				sid++
			}
			if mode == "replacement failed" || mode == "replacement idle" || mode == "replacement blocked" {
				if err := f.owner.StartWithoutSettings(ctx, id, sid); err != nil {
					t.Fatal(err)
				}
				next, _, _ := f.core.current(ctx, f.core.Store.DB, id)
				input := session.Input{Kind: session.StartTimeout}
				if mode == "replacement blocked" {
					input = session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: []string{".agent/settings.json"}}}
				}
				if mode == "replacement idle" {
					input = session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}
				}
				if err := f.core.Machine.Apply(ctx, next, input); err != nil {
					t.Fatal(err)
				}
			}
			before := f.threadState(t, id)
			events, calls := count(t, f.core.Store, "events"), f.runner.Calls()
			a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose}).(control.BlockedStartCloser)
			if err := a.CloseBlockedStart(ctx, id, sid); !errors.Is(err, session.ErrRefused) {
				t.Fatalf("close: %v", err)
			}
			if f.threadState(t, id) != before || count(t, f.core.Store, "events") != events || f.runner.Calls() != calls {
				t.Fatal("ineligible choice changed something")
			}
		})
	}
}

// A machine event may arrive after the core's read even while the thread
// lock excludes other choices. The callback must validate in the close's tx.
type beforeBlockedShut struct {
	Runner
	before func()
}

func (r beforeBlockedShut) Shut(ctx context.Context, sid int64, reason string, also ...func(*store.Tx) error) error {
	r.before()
	return r.Runner.Shut(ctx, sid, reason, also...)
}

func TestCloseBlockedStartRechecksInsideMutation(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{})
	id, sid := f.blocked(t, "t", ".agent/settings.json")
	calls := f.runner.Calls()
	f.core.Runner = beforeBlockedShut{Runner: f.runner, before: func() {
		if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
			data, _ := json.Marshal(map[string]any{"session": sid, "from": "creating", "to": "failed", "reason": "timeout"})
			_, err := tx.Append(ctx, control.Event{Thread: id, Scope: "s", Kind: session.KindState, Data: data})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}}
	a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose}).(control.BlockedStartCloser)
	if err := a.CloseBlockedStart(ctx, id, sid); !errors.Is(err, session.ErrRefused) {
		t.Fatalf("close: %v", err)
	}
	if f.threadState(t, id) != control.Failed || f.runner.Calls() != calls || len(f.eventsOf(t, id, KindStartChosen)) != 0 {
		t.Fatal("changed eligibility was ignored")
	}
}

func TestCloseBlockedStartRequiresCheckedMachine(t *testing.T) {
	ctx := context.Background()
	f, id, sid, _ := awayFixture(t)
	a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpClose}).(control.BlockedStartCloser)
	events, calls := count(t, f.core.Store, "events"), f.runner.Calls()
	if err := a.CloseBlockedStart(ctx, id, sid); !errors.Is(err, ErrMachineUnchecked) {
		t.Fatalf("unchecked machine: %v", err)
	}
	if f.threadState(t, id) != control.Running || count(t, f.core.Store, "events") != events || f.runner.Calls() != calls {
		t.Fatal("unchecked machine was changed")
	}
}
