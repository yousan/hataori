package supervisor

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// A wake is neither made nor sent while a person's message to the
// supervisor's thread is held, refused because a wake's conversation ran
// and waiting to be tried again: the message goes first (#1411). Once it is
// no longer held, the wake is made.
func TestAWakeWaitsForAHeldMessage(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, "", "")
	held := true
	var slept, stored int
	stop := errors.New("stored")
	r := newWaking(&Waker{Core: c, Scope: "c1", Log: c.Log, Clock: at(besideNow),
		Sleep: func(context.Context, control.ThreadID) (bool, bool, error) {
			slept++
			return true, false, nil
		},
		Hook: func(step string) error {
			if step == "stored" {
				stored++
				return stop
			}
			return nil
		},
		inputHeld: func(id control.ThreadID) bool {
			if id != own {
				t.Errorf("asked about thread %d, want the supervisor's %d", id, own)
			}
			return held
		}})
	r.api = c.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead | control.OpSend, NoAnswer: true})
	if err := r.event(ctx, turnEnd(20, worker)); err != nil {
		t.Fatal(err)
	}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if slept != 0 || stored != 0 || r.sending != nil || !r.held {
		t.Fatalf("while a message is held: put to sleep %d times, stored %d, sending %v, held %v; want nothing, and the wake held",
			slept, stored, r.sending, r.held)
	}
	held = false
	if err := r.attempt(ctx); err == nil || err.Error() != stop.Error() {
		t.Fatalf("once the message was taken: %v, want the wake stored", err) // the hook stops it there
	}
	if slept == 0 || stored != 1 {
		t.Fatalf("once the message was taken: put to sleep %d times, stored %d; want the wake made", slept, stored)
	}
}
