package supervisor

import (
	"context"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// sendsTo records the wakes given to its API, which does the rest.
type sendsTo struct {
	control.API
	sent []control.ThreadID
}

func (s *sendsTo) Send(_ context.Context, id control.ThreadID, _ string, _ control.Input, _ control.Busy) error {
	s.sent = append(s.sent, id)
	return nil
}

// An idle supervisor's thread whose agent went on past a non-blocking
// question of its own keeps that question open until a new turn starts, so
// it cannot be put to sleep for a wake (#2031). When that question is all
// that keeps it awake, the wake goes at the first attempt into the
// conversation the question is in, instead of being held forever: the
// thread's own, or a wake's (core.Core.AsFresh takes it there). A blocking
// question leaves the thread waiting: no wake is sent into it. A sleep refused for
// another reason, such as a person at its terminal, still holds the wake,
// with a question open or not.
func TestAWakeIsNotHeldByAnOpenNonBlockingQuestion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state control.State
		open  bool // a question of the session is open
		asked bool // Sleep: the question is all that keeps it awake
		aside bool // the question is in a wake's conversation
		want  string
	}{
		{"non-blocking question open in the thread's own conversation", control.Idle, true, true, false, "own"},
		{"non-blocking question open in a wake's conversation", control.Idle, true, true, true, "fresh"},
		{"non-blocking question open and a person at the terminal", control.Idle, true, false, false, "held"},
		{"blocking question open: the thread waits", control.Waiting, true, false, false, "held"},
		{"sleep refused with no question open", control.Idle, false, false, false, "held"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			beside(t, c, tc.state, "", "")
			exec(t, c, fmt.Sprintf(`INSERT INTO sessions(id,thread_id,agent,agent_session_id,state,created_at,updated_at) VALUES(1,%d,'fake','sv','%s',0,0)`, own, tc.state))
			if tc.aside {
				exec(t, c, `UPDATE sessions SET set_aside = 'own', agent_session_id = 'wake' WHERE id = 1`)
			}
			if tc.open {
				exec(t, c, `INSERT INTO requests(session_id,request,handle,state,opened_at) VALUES(1,'q','handle','open',1)`)
			}
			var slept int
			r := newWaking(&Waker{Core: c, Scope: "c1", Log: c.Log, Clock: at(besideNow),
				// As runner.Runner.SleepUnlessAsked, which refuses an idle
				// session with a question open.
				Sleep: func(context.Context, control.ThreadID) (bool, bool, error) {
					slept++
					return false, tc.asked, nil
				}})
			caller := control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead | control.OpSend, NoAnswer: true}
			fresh, plain := &sendsTo{API: c.AsFresh(caller)}, &sendsTo{API: c.As(caller)}
			r.api, r.plain = fresh, plain
			if err := r.event(ctx, turnEnd(20, worker)); err != nil {
				t.Fatal(err)
			}
			if err := r.attempt(ctx); err != nil {
				t.Fatal(err)
			}
			got := "held"
			switch {
			case len(fresh.sent) > 0 && len(plain.sent) > 0:
				got = "both"
			case len(fresh.sent) > 0:
				got = "fresh"
			case len(plain.sent) > 0:
				got = "own"
			}
			if got != tc.want {
				t.Fatalf("at the first attempt after the quiet period the wake went %s (fresh %v, own %v, held %v, put to sleep %d times); want %s",
					got, fresh.sent, plain.sent, r.held, slept, tc.want)
			}
			if sent := append(fresh.sent, plain.sent...); got != "held" && (fmt.Sprint(sent) != fmt.Sprint([]control.ThreadID{own}) || r.sending != nil) {
				t.Fatalf("sent to %v, still sending %v; want once to %d, given", sent, r.sending, own)
			}
			if got == "held" && !r.held {
				t.Fatal("nothing was sent, but the wake is not held")
			}
		})
	}
}
