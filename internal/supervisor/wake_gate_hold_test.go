package supervisor

import (
	"context"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
)

// holdGate holds until a time, and lets the turn ends through or not.
type holdGate struct {
	pass  bool
	until time.Time
}

func (g holdGate) Admit(_ context.Context, _ string, ends []Ended) ([]Ended, time.Time, error) {
	if g.pass {
		return ends, g.until, nil
	}
	return nil, g.until, nil
}

// A gate that lets an exception through its long hold, then a later gate
// that holds it a shorter while: the wake is tried again at the shorter
// hold's end, not the longer one's (#1813).
func TestWakeRechecksAtTheEarliestGateHold(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	c.People = people.New(nil, "owner", nil)
	c.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
	beside(t, c, control.Idle, control.Idle, control.Idle)
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	clock := &releaseClock{at: at(besideNow), timers: map[<-chan time.Time]releaseTimer{}}
	hour, short := besideNow.Add(time.Hour), besideNow.Add(5*time.Minute)
	r := newWaking(&Waker{Core: c, Scope: "c1", Clock: clock, Log: c.Log, Quiet: time.Minute,
		Gates: []Gate{holdGate{pass: true, until: hour}, holdGate{until: short}}})
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	r.caught = true
	if err := r.event(ctx, turnEnd(20, worker)); err != nil {
		t.Fatal(err)
	}
	if r.quiet == nil {
		t.Fatal("no quiet timer for the turn end")
	}
	clock.fire(t, r.quiet)
	r.quiet = nil
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if r.later == nil || !r.until.Equal(short) {
		t.Fatalf("held until %v, want %v", r.until, short)
	}
}
