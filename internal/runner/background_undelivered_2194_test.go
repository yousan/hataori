package runner

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// A turn that failed only because its input never reached the agent carries
// the background count of the completed turn before it: that count holds for
// the completed wait, not the failure wait. A turn that failed for another
// reason still holds its count for the failure wait only (#2194). Records
// only, aged between the two waits: no host or tmux runs.
func TestUndeliveredInputKeepsCompletedBackgroundWait2194(t *testing.T) {
	type turn struct {
		status, reason string
		background     int
	}
	completed := turn{session.Completion, "", 1}
	cases := []struct {
		name  string
		turns []turn
		held  bool
	}{
		{"not delivered after completed", []turn{completed, {session.Failure, string(agent.NotDelivered), 1}}, true},
		{"not taken after completed", []turn{completed, {session.Failure, string(agent.NotTaken), 1}}, true},
		{"two undelivered after completed", []turn{completed, {session.Failure, string(agent.NotDelivered), 1}, {session.Failure, string(agent.NotTaken), 1}}, true},
		{"api error after completed", []turn{completed, {session.Failure, string(agent.APIError), 1}}, false},
		{"crash after completed", []turn{completed, {session.Failure, session.ReasonCrashed, 1}}, false},
		{"interrupted after completed", []turn{completed, {session.Failure, session.ReasonInterrupted, 1}}, false},
		{"not delivered after api error", []turn{{session.Failure, string(agent.APIError), 1}, {session.Failure, string(agent.NotDelivered), 1}}, false},
		{"not delivered after completed without tasks", []turn{{session.Completion, "", 0}, {session.Failure, string(agent.NotDelivered), 1}}, false},
		{"not delivered alone", []turn{{session.Failure, string(agent.NotDelivered), 1}}, false},
	}
	f := newFixture(t, options{})
	r := f.run
	if session.BackgroundWait >= 2*time.Hour || session.CompletedBackgroundWait <= 2*time.Hour {
		t.Fatalf("the waits %v and %v do not bound an age of 2h", session.BackgroundWait, session.CompletedBackgroundWait)
	}
	updated := time.Now().Add(-2 * time.Hour).UnixMilli()
	for i, c := range cases {
		id := int64(i + 1)
		if _, err := f.st.DB.Exec(`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (?, 's', ?, 'owner', 'idle', 0, 0)`, id, fmt.Sprint("t", id)); err != nil {
			t.Fatal(err)
		}
		if _, err := f.st.DB.Exec(`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (?, ?, 'test', 'idle', 0, ?)`, id, id, updated); err != nil {
			t.Fatal(err)
		}
		for _, tu := range c.turns {
			if _, err := f.st.DB.Exec(`INSERT INTO turns (session_id, started_by, started_at, ended_at, status, reason, background) VALUES (?, 'caller', 0, 1, ?, ?, ?)`, id, tu.status, tu.reason, tu.background); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx := context.Background()
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var n, stale int
			if err := f.st.Update(ctx, func(tx *store.Tx) (err error) {
				n, stale, _, err = r.backgroundStale(ctx, tx, int64(i+1))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			want, wantStale := 0, 1
			if c.held {
				want, wantStale = 1, 0
			}
			if n != want || stale != wantStale {
				t.Fatalf("background %d, stale %d after 2h without news; want %d, %d", n, stale, want, wantStale)
			}
		})
	}
}
