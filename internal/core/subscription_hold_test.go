package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

func TestSubscriptionHeldWorkNeedsFreshExecutionAuthority(t *testing.T) {
	for _, kind := range []string{"send", "answer", "stop"} {
		for _, shared := range []bool{false, true} {
			name := kind + "/unknown"
			if shared {
				name = kind + "/shared"
			}
			t.Run(name, func(t *testing.T) {
				f, id, sid, _ := awayFixture(t)
				subscriptionPeople(f)
				knownShared := false
				f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return knownShared }}
				a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
				ctx := context.Background()
				var call func() error
				switch kind {
				case "send":
					call = func() error {
						return a.Send(ctx, id, "held-subscription", control.Input{Text: "retained raw input"}, control.Deliver)
					}
				case "answer":
					f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "original", Text: "choice?"}})
					call = func() error {
						return a.Answer(ctx, session.RequestHandle(sid, "original"), control.Answer{Text: "retained answer"})
					}
				case "stop":
					call = func() error { return a.Stop(ctx, id, 0) }
				}
				if err := call(); err != nil && !errors.Is(err, ErrActionHeld) {
					t.Fatal(err)
				}
				if n := count(t, f.core.Store, "machine_held_actions"); n != 1 {
					t.Fatalf("raw hold count=%d", n)
				}
				if len(f.runner.calls) != 0 {
					t.Fatalf("unknown login executed: %v", f.runner.calls)
				}
				knownShared = shared
				awayReady(t, f, sid)
				for i := 0; i < 2; i++ {
					if err := f.core.DispatchHeld(ctx); err != nil {
						t.Fatal(err)
					}
				}
				want := 0
				if shared {
					want = 1
				}
				if len(f.runner.calls) != want {
					t.Fatalf("execution count=%d want=%d: %v", len(f.runner.calls), want, f.runner.calls)
				}
				var state string
				if err := f.core.Store.DB.QueryRow(`SELECT state FROM machine_held_actions WHERE thread_id=?`, id).Scan(&state); err != nil {
					t.Fatal(err)
				}
				if !shared && state != "refused" {
					t.Fatalf("unknown release state=%s", state)
				}
			})
		}
	}
}

func TestSubscriptionHoldDoesNotExemptReadyOrUngrantedCalls(t *testing.T) {
	for _, ready := range []bool{false, true} {
		f, id, sid, _ := awayFixture(t)
		subscriptionPeople(f)
		f.core.Subscriptions = &Subscriptions{}
		if ready {
			awayReady(t, f, sid)
		}
		may := control.Ops(0)
		if ready {
			may = all
		}
		a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: may})
		if err := a.Send(context.Background(), id, "not-authorized", control.Input{Text: "must not execute"}, control.Deliver); !errors.Is(err, ErrForbidden) {
			t.Fatalf("ready=%v: %v", ready, err)
		}
		if len(f.runner.calls) != 0 || count(t, f.core.Store, "machine_held_actions") != 0 {
			t.Fatal("unauthorized call retained or executed")
		}
	}
}

func TestSubscriptionAwayBecomingReadyDoesNotBypassExecutionCheck(t *testing.T) {
	f, id, sid, _ := awayFixture(t)
	subscriptionPeople(f)
	f.core.Subscriptions = &Subscriptions{}
	status := f.core.Away.Status
	f.core.Away.Status = func(ctx context.Context, key string) (control.MachineAvailability, error) {
		awayReady(t, f, sid)
		return status(ctx, key)
	}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
	if err := a.Send(context.Background(), id, "became-ready", control.Input{Text: "not authorized"}, control.Deliver); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if len(f.runner.calls) != 0 || count(t, f.core.Store, "machine_held_actions") != 0 {
		t.Fatal("ready transition bypassed login check")
	}
}

func TestSubscriptionNoHoldExemptionForDestructiveOperations(t *testing.T) {
	f, id, _, _ := awayFixture(t)
	subscriptionPeople(f)
	f.core.Subscriptions = &Subscriptions{}
	a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all | control.OpClose | control.OpRemove})
	for name, call := range map[string]func() error{
		"close":  func() error { return a.CloseThread(context.Background(), id) },
		"remove": func() error { return a.RemoveThread(context.Background(), id) },
	} {
		if err := call(); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(f.runner.calls) != 0 || count(t, f.core.Store, "machine_held_actions") != 0 {
		t.Fatal("non-hold operation gained an exemption")
	}
}
