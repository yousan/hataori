package session

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

func TestStaleCompletion1040CannotEndLaterMachineTurn(t *testing.T) {
	m, sid := newMachine(t, control.Idle)
	feed(t, m, sid, Input{Kind: Send, Key: "old"})
	var old int64
	if err := m.Store.DB.QueryRow(`SELECT id FROM turns WHERE ended_at IS NULL`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	feed(t, m, sid, ag(agent.Event{Kind: agent.TurnEnded, NativeTurn: "old", Turn: old}))
	feed(t, m, sid, Input{Kind: Send, Key: "new"})
	for _, status := range []agent.EndStatus{agent.Completed, agent.Failed, agent.Interrupted} {
		if err := m.Apply(context.Background(), sid, ag(agent.Event{Kind: agent.TurnEnded, NativeTurn: "old", Turn: old, Status: status})); !errors.Is(err, ErrRefused) {
			t.Fatalf("stale %v end: %v", status, err)
		}
	}
	if err := m.Apply(context.Background(), sid, ag(agent.Event{Kind: agent.TurnEnded, NativeTurn: "unbound"})); !errors.Is(err, ErrRefused) {
		t.Fatalf("unbound native completion: %v", err)
	}
	var current int64
	if err := m.Store.DB.QueryRow(`SELECT id FROM turns WHERE trigger='new' AND ended_at IS NULL`).Scan(&current); err != nil {
		t.Fatal(err)
	}
	feed(t, m, sid, ag(agent.Event{Kind: agent.TurnEnded, NativeTurn: "new", Turn: current}))
	var n int
	if err := m.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE status='completion'`).Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
