package chat

import (
	"context"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

const refused1095Text = "Nothing was stopped: the window is in copy mode: the agent's window did not take the interrupt; the turn goes on."

// held1095Front holds the scheduler before any conversation can drain. The
// option runs before newFront starts Outbox.Run, so a partial pending snapshot
// cannot already be in flight. No production sender or shared fixture changes.
func held1095Front(t *testing.T) (*front, func()) {
	t.Helper()
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Outbox.init()
		fe.Outbox.mu.Lock()
	})
	var once sync.Once
	release := func() { once.Do(f.fe.Outbox.mu.Unlock) }
	// Register after newFront: unlock before its cleanup cancels/waits for Run,
	// including when an assertion fails while delivery is held.
	t.Cleanup(release)
	return f, release
}

// hold1095Idle waits for the previous drain to finish before holding its next
// snapshot. Merely waiting for a post's acknowledgement would leave the drain
// running and able to pick up a new refusal without taking the scheduler lock.
func hold1095Idle(t *testing.T, f *front, conv surface.Conversation) func() {
	t.Helper()
	waitFor(t, "the controlled conversation's previous drain to finish", func() bool {
		f.fe.Outbox.mu.Lock()
		if f.fe.Outbox.busy[conv] {
			f.fe.Outbox.mu.Unlock()
			return false
		}
		return true // keep the scheduler held
	})
	var once sync.Once
	release := func() { once.Do(f.fe.Outbox.mu.Unlock) }
	t.Cleanup(release)
	return release
}

func pending1095(t *testing.T, f *front, conv surface.Conversation, want int) []pending {
	t.Helper()
	rows, err := f.fe.Outbox.pendingRows(context.Background(), conv)
	if err != nil || len(rows) != want {
		t.Fatalf("pending snapshot: rows=%d, want %d, err=%v", len(rows), want, err)
	}
	for _, r := range rows {
		m, _, err := decode(r.message)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("pending event=%d part=%d text=%q", r.event, r.part, m.Text)
	}
	return rows
}

func wait1095Sent(t *testing.T, f *front, rows []pending) {
	t.Helper()
	waitFor(t, "confirmed delivery of the controlled pending snapshot", func() bool {
		for _, r := range rows {
			_, sent, err := f.fe.Outbox.Sent(context.Background(), r.event, r.part)
			if err != nil {
				t.Fatal(err)
			}
			if !sent {
				return false
			}
		}
		return true
	})
}

func posts1095(f *front, conv surface.Conversation) []fake.Call {
	var posts []fake.Call
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpPost {
			posts = append(posts, c)
		}
	}
	return posts
}

func refusal1095(t *testing.T, calls []fake.Call) fake.Call {
	t.Helper()
	var refusal fake.Call
	n := 0
	for _, c := range calls {
		if c.Message.Text == refused1095Text {
			refusal = c
			n++
		}
	}
	if n != 1 {
		t.Fatalf("delivered %d refusal notices, want exactly one; posts: %s", n, texts(calls))
	}
	return refusal
}
