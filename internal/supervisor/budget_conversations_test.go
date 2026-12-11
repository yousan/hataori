package supervisor

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// The sends and starts of every conversation of a scope are counted
// together, against the one budget of the scope: each conversation calls as
// the scope's supervisor, and the scope has one Budget. Two conversations
// that together reach sends_per_hour leave neither another send nor start.
func TestBudgetPoolsSendsOfConversations(t *testing.T) {
	ctx := context.Background()
	s, _ := outsideSessions(t)
	const convA, convB, target = 2, 3, 4
	for _, id := range []int{convA, convB} {
		exec(t, s.Core, fmt.Sprintf(`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
			VALUES (%d, 'c1', 'k%d', 'p', 'idle', 1, 'conversation', '/root/confined/%d', 0, 0)`, id, id, id))
	}
	exec(t, s.Core, fmt.Sprintf(`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, created_at, updated_at)
		VALUES (%d, 'c1', 'k%d', 'owner', 'creating', 0, 'ordinary', 0, 0)`, target, target))
	sessionOf(t, s.Core, target, target)
	const sends = 4
	sc := s.Scopes["c1"]
	sc.Limits.Sends = sends
	s.Scopes["c1"] = sc
	s.Budgets = map[string]*Budget{"c1": {Core: s.Core, Scope: "c1", Limits: sc.Limits, Clock: at(besideNow), Zone: time.UTC, Log: s.Log}}

	n := 0
	send := func(from control.ThreadID) error {
		n++
		return s.API("c1", from).Send(ctx, target, fmt.Sprintf("send-%d", n), control.Input{Text: "look"}, control.Refuse)
	}
	start := func(from control.ThreadID) error {
		n++
		_, err := s.API("c1", from).Start(ctx, control.StartRequest{Scope: "c1", Key: fmt.Sprintf("start-%d", n),
			Repo: "o/listed", Input: control.Input{Text: "work"}})
		return err
	}
	// Under propose each call is a proposal, which counts as the send or
	// start it would make. Neither conversation alone reaches the limit.
	for i, call := range []struct {
		name string
		do   func(control.ThreadID) error
		from control.ThreadID
	}{
		{"send", send, convA}, {"start", start, convB}, {"start", start, convA}, {"send", send, convB},
	} {
		if err := call.do(call.from); !errors.Is(err, control.ErrProposed) {
			t.Fatalf("call %d, a %s from conversation %d: %v; want a proposal", i+1, call.name, call.from, err)
		}
	}
	refused := func(when string) {
		t.Helper()
		for _, from := range []control.ThreadID{convA, convB} {
			if err := send(from); !errors.Is(err, control.ErrForbidden) {
				t.Errorf("%s: a send from conversation %d past the scope's limit: %v; want refused", when, from, err)
			}
			if err := start(from); !errors.Is(err, control.ErrForbidden) {
				t.Errorf("%s: a start from conversation %d past the scope's limit: %v; want refused", when, from, err)
			}
		}
		u, err := s.Budgets["c1"].Used(ctx)
		if err != nil || u.Sends != sends {
			t.Errorf("%s: used %d sends and starts, %v; want %d", when, u.Sends, err, sends)
		}
	}
	refused("counted as granted")
	// The store stamps events with the wall clock: move the proposals into
	// the hour the budget's clock stands in, and count them again from the
	// event log alone, as a budget does after a restart.
	exec(t, s.Core, fmt.Sprintf(`UPDATE events SET time = %d WHERE kind = 'proposal_made'`, besideNow.UnixMilli()))
	s.Budgets["c1"] = &Budget{Core: s.Core, Scope: "c1", Limits: sc.Limits, Clock: at(besideNow), Zone: time.UTC, Log: s.Log}
	refused("counted from the event log")
}

// Turns that a person's chat message started in a conversation (a caller's
// turn with the person as principal and no wake key) are not among the
// hour's turns, so that they never hold back a wake of the own thread; their
// tokens are among the day's.
func TestBudgetAdmitsWakePastPersonConversationTurns(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	const turns = 20
	var want int64
	for i := range turns {
		id := []int{older, newer}[i%2]
		when := besideNow.Add(-time.Duration(i) * time.Minute)
		exec(t, c, fmt.Sprintf(`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES
			(%d, 'c1', '', %d, %d, 'turn_started', '{"by":"caller","principal":"ann","from":"chat:ann","key":"m%d","session":%d,"turn":%d}'),
			(%d, 'c1', '', %d, %d, 'usage', '{"input":100,"output":10,"cache_read":0,"cache_write":0,"session":%d,"turn":%d}')`,
			10+2*i, id, when.UnixMilli(), i, id, 100+i, 11+2*i, id, when.UnixMilli(), id, 100+i))
		want += 110
	}
	b := &Budget{Core: c, Scope: "c1", Clock: at(besideNow), Zone: time.UTC, Limits: Limits{Turns: 12}, Log: c.Log}
	wake := []Ended{{Thread: worker, Event: turnEnd(80, worker)}}
	kept, until, err := b.Admit(ctx, "c1", wake)
	if err != nil || len(kept) != 1 || kept[0].Thread != worker || !until.IsZero() {
		t.Errorf("the own thread's wake: kept %v, held until %v, %v; want it admitted", kept, until, err)
	}
	u, err := b.Used(ctx)
	if err != nil || u.Turns != 0 || u.Tokens != want {
		t.Errorf("used %d turns and %d tokens, %v; want 0 and %d", u.Turns, u.Tokens, err, want)
	}
}
