package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface/fake"
)

// wakeWaitRunner completes a fake resume and takes its first input, as the
// runner does. It records both resumed and subsequently delivered inputs.
type wakeWaitRunner struct {
	*starts
	st *store.Store
}

func (r *wakeWaitRunner) Resume(ctx context.Context, sid int64, in core.FirstInput) error {
	err := r.st.Update(ctx, func(tx *store.Tx) error {
		var seq uint64
		if err := tx.QueryRowContext(ctx, `SELECT last_seq FROM sessions WHERE id = ?`, sid).Scan(&seq); err != nil {
			return err
		}
		m := &session.Machine{Store: r.st}
		if err := m.ApplyTx(ctx, tx, sid, session.Input{Kind: session.AgentEvent,
			Agent: agent.Event{Seq: seq + 1, Kind: agent.SessionReady, SessionID: "conversation"}}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET first_input = '', launch = 0 WHERE id = ?`, sid); err != nil {
			return err
		}
		return m.ApplyTx(ctx, tx, sid, session.Input{Kind: session.Send, Principal: in.Principal, From: in.From, Key: in.Key, Text: in.Text})
	})
	if err == nil {
		r.record("deliver " + in.Text)
	}
	return err
}

func TestFollowUpWaitsForWakeOnceAcrossRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	d, lb, r := fake.New(), &logBuf{}, &wakeWaitRunner{starts: &starts{}}
	open := func() *front {
		st := openStore(t, root)
		t.Cleanup(func() { st.Close() })
		r.st = st
		lg := slog.New(slog.NewTextHandler(lb, nil))
		fe := &FrontEnd{Name: "chat", Driver: d, Trigger: "!go", People: testPeople(), Log: lg,
			Outbox: &Outbox{Store: st, Client: "chat", Driver: d, Log: lg},
			Scopes: map[string]Scope{channel: {Enabled: true}}}
		c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Log: lg, Agent: "agent", Runner: r,
			Workspaces: workspaces{}, People: testPeople(), Scopes: map[string]core.Scope{channel: {Enabled: true, Owner: "chat"}},
			Owners: map[string]control.ScopeOwner{"chat": fe}}
		fe.API = c.As
		return &front{fe: fe, driver: d, runner: r.starts, log: lb, core: c}
	}
	f := open()
	id := f.runningThread(t)
	f.setKind(t, id, control.KindSupervisor)
	end := func() {
		t.Helper()
		var seq uint64
		if err := f.core.Store.DB.QueryRow(`SELECT last_seq FROM sessions WHERE id = 1`).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		for _, in := range []session.Input{
			{Kind: session.AgentEvent, Agent: agent.Event{Seq: seq + 1, Kind: agent.TurnEnded, Status: agent.Completed}},
			{Kind: session.IdleTimeout},
		} {
			if err := f.core.Machine.Apply(ctx, 1, in); err != nil {
				t.Fatal(err)
			}
		}
	}
	end()
	fresh := f.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend, NoAnswer: true})
	if err := fresh.Send(ctx, id, "wake", control.Input{Text: "wake input"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	conv := f.conv(id)
	first := d.Inject(conv, fake.Person(owner), "one")
	// The actual core error still matches ErrBusy and keeps its wire text.
	err := f.fe.followUp(first)
	if !errors.Is(err, core.ErrBusy) || !errors.Is(err, control.ErrWakeRunning) ||
		err.Error() != fmt.Sprintf("core: send to %v: a wake's conversation runs: a turn is running", id) {
		t.Fatalf("wake refusal: %v", err)
	}
	f.fe.Message(first)
	second := d.Inject(conv, fake.Person(owner), "two")
	f.fe.Message(second)
	assertWaiting := func() {
		t.Helper()
		for range 3 {
			f.fe.catchUp(ctx, conv)
		}
		if got := strings.Join(r.handed(), "; "); got != "deliver first input; deliver wake input" {
			t.Fatalf("input delivered during wake: %s", got)
		}
		if got := f.storedCursor(conv); got != "" {
			t.Fatalf("cursor advanced while waiting: %q", got)
		}
		var notices int
		if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE event = 0`).Scan(&notices); err != nil || notices != 0 {
			t.Fatalf("waiting created a user notice: %d, %v", notices, err)
		}
		waits := 0
		for _, line := range lb.lines() {
			if strings.Contains(line, "level=ERROR") {
				t.Errorf("unexpected error: %s", line)
			}
			if strings.Contains(line, "waiting for the wake's turn to end") {
				waits++
				if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "message="+first.Ref.ID) {
					t.Errorf("unexpected waiting log: %s", line)
				}
			}
		}
		if waits != 1 {
			t.Errorf("waiting logs = %d, want 1", waits)
		}
	}
	assertWaiting()
	// Close the database and rebuild the core and front end: no in-memory
	// retry or log suppression state survives this restart during the wake.
	if err := f.core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	f = open()
	assertWaiting()
	end()
	f.fe.catchUp(ctx, conv)
	f.fe.Message(first)
	f.fe.Message(second)
	f.fe.catchUp(ctx, conv)
	if got := strings.Join(r.handed(), "; "); got != "deliver first input; deliver wake input; deliver one; deliver two" {
		t.Fatalf("delivery after wake: %s", got)
	}
	if got := f.storedCursor(conv); got != second.Cursor {
		t.Fatalf("cursor = %q, want %q", got, second.Cursor)
	}
}

type failingWakeWaitSend struct {
	control.API
	err error
}

func (a failingWakeWaitSend) Send(context.Context, control.ThreadID, string, control.Input, control.Busy) error {
	return a.err
}

func TestFollowUpOtherSendErrorsRemainErrors(t *testing.T) {
	for _, want := range []error{errors.New("send unavailable"), fmt.Errorf("other busy condition: %w", core.ErrBusy)} {
		t.Run(want.Error(), func(t *testing.T) {
			f := newFront(t, workspaces{})
			id := f.runningThread(t)
			api := f.fe.API
			f.fe.API = func(c control.Caller) control.API { return failingWakeWaitSend{api(c), want} }
			in := f.driver.Inject(f.conv(id), fake.Person(owner), "one")
			if err := f.fe.followUp(in); !errors.Is(err, want) {
				t.Fatalf("Send error = %v, want %v", err, want)
			}
			found := false
			for _, line := range f.log.lines() {
				if strings.Contains(line, "level=ERROR") && strings.Contains(line, "follow-up: send failed") && strings.Contains(line, want.Error()) {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing Send error log: %v", f.log.lines())
			}
		})
	}
}
