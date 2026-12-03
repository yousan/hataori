package chat

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

var t0 = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

func withClock(c *clock) func(*FrontEnd) {
	return func(fe *FrontEnd) {
		fe.Now, fe.Tick, fe.Outbox.Now = c.now, 2*time.Millisecond, c.now
	}
}

// at appends an event of thread id at the time t0+s.
func (f *front) at(t *testing.T, id control.ThreadID, s int, kind string, data map[string]any) {
	t.Helper()
	data["session"] = 1
	b, _ := json.Marshal(data)
	err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.Append(context.Background(), control.Event{Thread: id, Kind: control.EventKind(kind), Data: b,
			Time: t0.Add(time.Duration(s) * time.Second)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// advance waits until the reader has read every stored event, then sets
// the clock to t0+s.
func (f *front) advance(t *testing.T, c *clock, s int) {
	t.Helper()
	waitFor(t, "the reader to catch up", func() bool {
		var head, pos uint64
		f.fe.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos), 0) FROM events`).Scan(&head)
		f.fe.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos), 0) FROM chat_cursors`).Scan(&pos)
		return pos >= head
	})
	c.set(t0.Add(time.Duration(s) * time.Second))
}

// settle lets the reader tick a few times at the clock's time.
func settle() { time.Sleep(30 * time.Millisecond) }
