package supervisor

import (
	"context"
	"testing"
)

// The reader that gives a held message is the one decided when it was held:
// a row kept before its conversation's agent started stays with the own
// thread's reader after the agent starts, and neither reader counts it
// twice or leaves it out; a row kept after it belongs to the conversation's
// reader. A conversation that closed hands its rows to the own reader
// (#2019).
func TestHeldMessageKeepsItsReaderWhenAgentStarts(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	db := c.Store.DB
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO threads (id, scope, key, started_by, state, kind, created_at, updated_at) VALUES (5, 'c1', 'talk', 'p', 'asleep', 'conversation', 0, 0)`)
	exec(`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (9, 5, 'fake', 'asleep', 0, 0)`)
	hold := func(text string, home int) {
		exec(`INSERT INTO supervisor_held (scope, thread, principal, text, at, home) VALUES ('c1', 5, 'p', ?, 1, ?)`, text, home)
	}
	hold("start", 0) // kept before the agent started
	own := &waking{w: &Waker{Core: c, Scope: "c1"}}
	talk := &waking{w: &Waker{Core: c, Scope: "c1", target: 5}}
	texts := func(r *waking) (out []string) {
		t.Helper()
		held, err := r.heldMessages(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range held {
			out = append(out, m.Text)
		}
		return out
	}
	check := func(when string, wantOwn, wantTalk []string) {
		t.Helper()
		for _, c := range []struct {
			name string
			r    *waking
			want []string
		}{{"own", own, wantOwn}, {"conversation", talk, wantTalk}} {
			got := texts(c.r)
			if len(got) != len(c.want) {
				t.Fatalf("%s: %s reader gives %q, want %q", when, c.name, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("%s: %s reader gives %q, want %q", when, c.name, got, c.want)
				}
			}
			if err := c.r.countHeld(ctx); err != nil || c.r.people != len(c.want) {
				t.Fatalf("%s: %s reader counts %d, %v; want %d", when, c.name, c.r.people, err, len(c.want))
			}
		}
	}
	check("before the agent", []string{"start"}, nil)
	// The conversation's agent starts: the runner records its spec.
	exec(`UPDATE sessions SET spec = 'agent' WHERE id = 9`)
	check("after the agent started", []string{"start"}, nil)
	hold("after", 1)
	check("a message kept after it", []string{"start"}, []string{"after"})
	exec(`UPDATE threads SET state = 'closed' WHERE id = 5`)
	check("after it closed", []string{"start", "after"}, nil)
}
