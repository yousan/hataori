package supervisor

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

func TestWorkerEndsHaveIndependentHomeReaders(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Waiting, control.Asleep)
	exec(t, c, `INSERT INTO thread_homes (thread, after, home) VALUES (2, 10, 1), (2, 30, 5)`)
	readers := []*waking{}
	for _, home := range []control.ThreadID{0, older, newer} {
		readers = append(readers, newWaking(&Waker{Core: c, Scope: "c1", target: home, Clock: at(besideNow), Log: c.Log}))
	}
	for _, e := range []control.Event{turnEnd(9, worker), turnEnd(20, worker), turnEnd(40, worker)} {
		for _, r := range readers {
			if err := r.event(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, want := range []uint64{40, 20, 0} {
		if got := readers[i].ended[worker].Pos; got != want {
			t.Fatalf("reader %d: end %d, want %d", i, got, want)
		}
	}
	if id, ready, err := readers[1].ready(ctx); err != nil || id != older || ready {
		t.Fatalf("blocked home: %d, %t, %v", id, ready, err)
	}
	if id, ready, err := readers[0].ready(ctx); err != nil || id != own || !ready {
		t.Fatalf("own beside blocked home: %d, %t, %v", id, ready, err)
	}
	if id, ready, err := readers[2].ready(ctx); err != nil || id != newer || !ready {
		t.Fatalf("asleep beside blocked home: %d, %t, %v", id, ready, err)
	}
	for _, state := range []control.State{control.Closed, control.Failed, control.Removed} {
		exec(t, c, fmt.Sprintf(`UPDATE threads SET state = '%s' WHERE id = 1`, state))
		if id, ready, err := readers[1].ready(ctx); err != nil || id != own || !ready {
			t.Fatalf("home %s: %d, %t, %v", state, id, ready, err)
		}
	}
}

func TestAcceptedHomeReceivesPersonCreatedWorkersResumeFailure(t *testing.T) {
	for _, tc := range []struct {
		name, creator string
		home          int
		after         uint64
		closed        bool
		want          control.ThreadID
		notified      bool
	}{
		{"person worker without home", "chat:ann", 0, 0, false, 0, false},
		{"home assigned after failure", "chat:ann", older, 30, false, 0, false},
		{"accepted conversation send", "chat:ann", older, 10, false, older, true},
		{"accepted own send", "chat:ann", own, 10, false, 0, true},
		{"closed accepted home", "chat:ann", older, 10, true, 0, true},
		{"legacy supervisor start", ID("c1"), 0, 0, false, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			beside(t, c, control.Idle, control.Idle, "")
			if err := Begin(ctx, c, "c1"); err != nil {
				t.Fatal(err)
			}
			exec(t, c, `UPDATE threads SET state='failed' WHERE id=2`,
				fmt.Sprintf(`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(5,'c1','',2,0,'thread_created','{"from":"%s"}')`, tc.creator))
			if tc.home != 0 {
				exec(t, c, fmt.Sprintf(`INSERT INTO thread_homes(thread,after,home) VALUES(2,%d,%d)`, tc.after, tc.home))
			}
			if tc.closed {
				exec(t, c, `UPDATE threads SET state='closed' WHERE id=1`,
					`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(15,'c1','',1,0,'state','{"to":"closed"}')`)
			}
			e := control.Event{Pos: 20, Thread: worker, Kind: "state", Data: []byte(`{"session":2,"from":"creating","to":"failed","reason":"start_failed"}`)}
			for _, home := range []control.ThreadID{0, older} {
				r := newWaking(&Waker{Core: c, Scope: "c1", target: home})
				if err := r.event(ctx, e); err != nil {
					t.Fatal(err)
				}
				want := tc.notified && home == tc.want
				if got := r.ended[worker]; (got.Pos == e.Pos) != want {
					t.Fatalf("reader %d failure position=%d, want notification=%v", home, got.Pos, want)
				}
			}
		})
	}
}

func TestConversationWakeStorageAndKeysAreIndependent(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	exec(t, c, `UPDATE supervisor_wakes SET pos = 10, since = 3, send_to = 20, send_key = 'hataori-wake-20-5', send_text = 'legacy' WHERE scope = 'c1'`)
	for _, home := range []control.ThreadID{older, newer} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: home})
		if err := r.load(ctx); err != nil {
			t.Fatal(err)
		}
		if r.pos != 3 || r.sending != nil {
			t.Fatalf("new reader inherited own pending wake: %+v", r)
		}
		r.pos = uint64(10 + home)
		r.sending = &wake{to: 40, key: fmt.Sprintf("%s~%d", WakeKey(own, 40), home), text: fmt.Sprint(home)}
		if err := r.store(ctx); err != nil {
			t.Fatal(err)
		}
		fresh := newWaking(r.w)
		if err := fresh.load(ctx); err != nil {
			t.Fatal(err)
		}
		if fresh.pos != r.pos || fresh.sending.key != r.sending.key || fresh.sending.text != r.sending.text {
			t.Fatalf("reader %d lost durable state", home)
		}
		key, err := keyFor(fresh.sending.key, 15, nil)
		if want := fmt.Sprintf("%s~%d", WakeKey(15, 40), home); err != nil || key != want {
			t.Fatalf("retargeted key %q, %v; want %q", key, err, want)
		}
	}
	ownReader := newWaking(&Waker{Core: c, Scope: "c1"})
	if err := ownReader.load(ctx); err != nil {
		t.Fatal(err)
	}
	if ownReader.pos != 10 || ownReader.sending.text != "legacy" {
		t.Fatal("conversation storage changed the legacy pending wake")
	}
}

func TestOneHomeCannotAcknowledgeAnotherHomesEnd(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Waiting, control.Idle)
	exec(t, c, `INSERT INTO supervisor_asked (scope, key, asks_in, person, thread, wake, woken, woken_home) VALUES ('c1', 'work', 1, 'ann', 2, 'other-wake', 40, 8)`,
		`INSERT INTO supervisor_conversation_given (scope, home, thread, upto) VALUES ('c1', 8, 2, 40)`)
	for _, home := range []control.ThreadID{0, older, newer} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: home})
		got, err := r.wokenTo(ctx, worker)
		want := uint64(0)
		if home == newer {
			want = 40
		}
		if err != nil || got != want {
			t.Fatalf("reader %d acknowledged %d, %v; want %d", home, got, err, want)
		}
	}
}

func TestAcceptedHomeWakeTracksInputLifetime(t *testing.T) {
	for _, tc := range []struct {
		name, state, first                 string
		launch                             int
		queued, started, fallback, waiting bool
	}{
		{name: "queued", state: "idle", queued: true, waiting: true},
		{name: "launch requested", state: "creating", first: `{"key":"wake"}`, launch: 1, waiting: true},
		{name: "process preparing", state: "creating", first: `{"key":"wake"}`, launch: 2, waiting: true},
		{name: "process awaits ready", state: "creating", first: `{"key":"wake"}`, waiting: true},
		{name: "closed queue", state: "closed", fallback: true},
		{name: "reopened after queue dropped", state: "asleep", first: `{"key":"wake"}`, fallback: true},
		{name: "failed launch", state: "failed", first: `{"key":"wake"}`, fallback: true},
		{name: "already started then closed", state: "closed", started: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			beside(t, c, control.Asleep, control.State(tc.state), control.Idle)
			exec(t, c, fmt.Sprintf(`INSERT INTO sessions (id, thread_id, agent, state, first_input, launch, created_at, updated_at) VALUES (1, 1, 'fake', '%s', '%s', %d, 0, 0)`, tc.state, tc.first, tc.launch))
			if err := c.Store.Update(ctx, func(tx *store.Tx) error {
				_, err := tx.Accept(ctx, "send:c1\x00wake", []byte(`{"thread":1}`))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if tc.queued {
				exec(t, c, `INSERT INTO waiting_inputs (thread_id, input, wake, pos) VALUES (1, '{"key":"wake"}', 1, 0)`)
			}
			if tc.started {
				exec(t, c, `INSERT INTO events (scope, thread, thread_id, time, kind, data) VALUES ('c1', '', 1, 0, 'turn_started', '{"key":"wake","session":1,"turn":1,"by":"caller"}')`)
			}
			r := newWaking(&Waker{Core: c, Scope: "c1", target: older})
			r.sending = &wake{key: "wake"}
			delivered, waiting, err := r.accepted(ctx)
			if err != nil || delivered != tc.started || waiting != tc.waiting || r.sending.fallback != tc.fallback {
				t.Fatalf("delivered=%v waiting=%v fallback=%v err=%v", delivered, waiting, r.sending.fallback, err)
			}
			if tc.fallback {
				if id, _, err := r.destination(ctx); err != nil || id != own {
					t.Fatalf("fallback to %d, %v", id, err)
				}
			}
		})
	}
}

func TestConversationReaderStartsAtCreation(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	exec(t, c, `UPDATE supervisor_wakes SET since = 3, pos = 30`,
		`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES (20,'c1','',1,0,'thread_created','{}')`)
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older})
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	if r.pos != 20 {
		t.Fatalf("new reader starts at %d, want creation position 20", r.pos)
	}
	var since uint64
	if err := c.Store.DB.QueryRow(`SELECT since FROM supervisor_conversation_wakes WHERE thread = 1`).Scan(&since); err != nil || since != 20 {
		t.Fatalf("since=%d, %v", since, err)
	}
	// A pre-existing conversation still cannot read before the scope began.
	exec(t, c, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES (1,'c1','',8,0,'thread_created','{}')`)
	r = newWaking(&Waker{Core: c, Scope: "c1", target: newer})
	if err := r.load(ctx); err != nil || r.pos != 3 {
		t.Fatalf("pre-existing conversation starts at %d, %v; want scope position 3", r.pos, err)
	}
}

func TestWorkerHomeUsesClosureAndReopenPositions(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Asleep, control.Idle)
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,10,1)`,
		`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
		(30,'c1','',1,0,'state','{"from":"idle","to":"closed","reason":"closed"}'),
		(50,'c1','',1,0,'state','{"from":"closed","to":"asleep","reason":"reopen"}'),
		(20,'c1','',2,0,'text','{"text":"before"}'),
		(40,'c1','',2,0,'text','{"text":"closed"}'),
		(60,'c1','',2,0,'text','{"text":"reopened"}')`)
	for _, tc := range []struct {
		pos  uint64
		home control.ThreadID
	}{{25, older}, {45, 0}, {65, older}} {
		got, err := (&Waker{Core: c}).homeOf(ctx, turnEnd(tc.pos, worker))
		if err != nil || got != tc.home {
			t.Fatalf("position %d: home %d, %v; want %d", tc.pos, got, err, tc.home)
		}
	}
	for _, tc := range []struct {
		home control.ThreadID
		want string
	}{{older, "before\n\nreopened"}, {0, "closed"}} {
		r := newWaking(&Waker{Core: c, target: tc.home})
		got, err := r.output(ctx, worker, 0, 100, 100, 0)
		if err != nil || got != tc.want {
			t.Fatalf("home %d output=%q, %v; want %q", tc.home, got, err, tc.want)
		}
	}
}

func TestClosedConversationReadersDoNotStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c := remindStore(t)
	c.People = people.New(nil, "owner", nil)
	beside(t, c, control.Idle, control.Closed, control.Removed)
	w := &Waker{Core: c, Scope: "c1", Owner: "owner", Log: c.Log}
	// An already closed conversation with no owned work gets no cursor or subscription.
	if err := w.homes(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	var n int
	if err := c.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_conversation_wakes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("started %d closed readers, %v", n, err)
	}
}

func TestConversationReaderStopsAfterClosureAndRestartsOnReopen(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	c.People = people.New(nil, "owner", nil)
	beside(t, c, control.Idle, control.Idle, "")
	w := &Waker{Core: c, Scope: "c1", Owner: "owner", Log: c.Log, target: older}
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	var marker uint64
	if err := c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		marker, err = tx.Append(ctx, control.Event{Thread: older, Kind: "state", Data: []byte(`{"session":0,"from":"creating","to":"idle","reason":"fixture"}`)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Bound reader lifecycle waits after the database fixture is ready.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	// Wait for the live subscription to catch up before closing it.
	for {
		var n int
		if err := c.Store.DB.QueryRow(`SELECT coalesce((SELECT pos FROM supervisor_conversation_wakes WHERE thread=1),0)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if uint64(n) >= marker {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("reader did not start")
		case <-time.After(time.Millisecond):
		}
	}
	if err := c.Store.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET state='closed' WHERE id=1`); err != nil {
			return err
		}
		_, err := tx.Append(ctx, control.Event{Thread: older, Kind: "state", Data: []byte(`{"session":0,"from":"idle","to":"closed","reason":"closed"}`)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("closed reader did not stop and join its subscription")
	}
	manager := &Waker{Core: c, Scope: "c1"}
	if needed, err := manager.needsReader(ctx, older); err != nil || needed {
		t.Fatalf("drained reader restarted: %v, %v", needed, err)
	}
	exec(t, c, `UPDATE threads SET state='asleep' WHERE id=1`)
	if needed, err := manager.needsReader(ctx, older); err != nil || !needed {
		t.Fatalf("reopened reader not restarted: %v, %v", needed, err)
	}
}

func TestRetriedConversationRestartsRetiredReader(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	c.People = people.New(nil, "owner", nil)
	beside(t, c, control.Idle, control.Failed, "")
	exec(t, c, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(1,'c1','',1,0,'state','{"session":1,"from":"creating","to":"failed","reason":"start_failed"}')`,
		`INSERT INTO thread_homes(thread,after,home) VALUES(2,0,1)`)
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	// The failed launch has already drained and retired its reader.
	exec(t, c, `INSERT INTO supervisor_conversation_wakes(scope,thread,pos,since,retired) VALUES('c1',1,1,1,1)`)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	caught, stored := make(chan struct{}, 1), make(chan struct{}, 1)
	w := &Waker{Core: c, Scope: "c1", Owner: "owner", Log: c.Log, Quiet: time.Millisecond,
		Hook: func(step string) error {
			switch step {
			case "homes caught up":
				select {
				case caught <- struct{}{}:
				case <-ctx.Done():
				}
			case "stored":
				select {
				case stored <- struct{}{}:
				case <-ctx.Done():
				}
				return errors.New("stop before sending the recorded home wake")
			}
			return nil
		}}
	done := make(chan error, 1)
	go func() { done <- w.homes(ctx) }()
	defer func() { cancel(); <-done }()
	// Ensure the manager finished its initial scan while the home was failed.
	select {
	case <-caught:
	case <-ctx.Done():
		t.Fatal("home manager did not catch up")
	}
	var end uint64
	if err := c.Store.Update(ctx, func(tx *store.Tx) error {
		// RetryConversation/again replaces the failed session without emitting
		// a state with reason reopen. Waiting for a place can leave it asleep
		// indefinitely, with no nonterminal state event before the worker ends.
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET state='asleep' WHERE id=1`); err != nil {
			return err
		}
		for _, e := range []control.Event{
			{Thread: older, Kind: "session_replaced", Data: []byte(`{"session":1,"new_session":2,"reason":"conversation called again"}`)},
			{Thread: worker, Kind: "text", Data: []byte(`{"session":3,"text":"after retry","final":true}`)},
		} {
			if _, err := tx.Append(ctx, e); err != nil {
				return err
			}
		}
		var err error
		end, err = tx.Append(ctx, turnEnd(0, worker))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stored:
	case <-ctx.Done():
		t.Fatal("retried conversation did not prepare its worker's wake")
	}
	var to uint64
	var key string
	if err := c.Store.DB.QueryRow(`SELECT send_to,send_key FROM supervisor_conversation_wakes WHERE thread=1`).Scan(&to, &key); err != nil {
		t.Fatal(err)
	}
	if to != end {
		t.Fatalf("wake covers %d, want worker end %d", to, end)
	}
	_, home, ok := ParseWakeKey(key)
	if !ok || home != older {
		t.Fatalf("wake key %q is not addressed to the retried home", key)
	}
	for _, home := range []control.ThreadID{0, older} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: home})
		if err := r.event(ctx, turnEnd(end, worker)); err != nil {
			t.Fatal(err)
		}
		want := 0
		text := ""
		if home == older {
			want, text = 1, "after retry"
		}
		if got := len(r.ended); got != want {
			t.Fatalf("reader %d holds %d worker ends, want %d", home, got, want)
		}
		if got, err := r.output(ctx, worker, 0, end, 100, end); err != nil || got != text {
			t.Fatalf("reader %d output %q, %v; want %q", home, got, err, text)
		}
	}
}

func TestClosedReaderDrainsPendingWorkBeforeRetiring(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Closed, "")
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	exec(t, c, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(30,'c1','',1,0,'state','{"to":"closed"}')`)
	w := &Waker{Core: c, Scope: "c1", target: older}
	r := newWaking(w)
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	r.read, r.caught, r.retiring = 30, true, true
	for _, pending := range []string{"folded", "sending", "background"} {
		switch pending {
		case "folded":
			r.ended[worker] = turnEnd(20, worker)
		case "sending":
			r.sending = &wake{to: 20, key: "pending", text: "pending"}
		case "background":
			r.waiting[worker] = turnEnd(20, worker)
		}
		if err := r.checkpoint(ctx); err != nil {
			t.Fatalf("retired with %s work: %v", pending, err)
		}
		if needed, err := w.needsReader(ctx, older); err != nil || !needed {
			t.Fatalf("lost %s reader: %v, %v", pending, needed, err)
		}
		r.ended = map[control.ThreadID]control.Event{}
		r.sending = nil
		r.waiting = map[control.ThreadID]control.Event{}
	}
	if err := r.checkpoint(ctx); !errors.Is(err, errReaderRetired) {
		t.Fatalf("drained reader: %v", err)
	}
}

func TestConversationGivenPrunesOnlyAtItsOwnCursor(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []control.ThreadID{older, newer} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: id})
		if err := r.load(ctx); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, c, `INSERT INTO supervisor_conversation_given(scope,home,thread,upto) VALUES('c1',1,2,20),('c1',8,2,20)`)
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older})
	if err := r.advance(ctx, 20); err != nil {
		t.Fatal(err)
	}
	var home int
	if err := c.Store.DB.QueryRow(`SELECT home FROM supervisor_conversation_given`).Scan(&home); err != nil || home != newer {
		t.Fatalf("remaining home=%d, %v; want blocked home's marker", home, err)
	}
}

func TestRetiredReaderCatchesReopenCompletionCloseBeforeManager(t *testing.T) {
	for _, tc := range []struct{ name, terminal, kind, data string }{
		{"reopen", "closed", "state", `{"to":"asleep","reason":"reopen"}`},
		{"retry", "failed", "session_replaced", `{"session":1,"new_session":2,"reason":"conversation called again"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			beside(t, c, control.Idle, control.Closed, "")
			if err := Begin(ctx, c, "c1"); err != nil {
				t.Fatal(err)
			}
			exec(t, c, `INSERT INTO supervisor_conversation_wakes(scope,thread,pos,since,retired) VALUES('c1',1,30,10,1)`,
				`INSERT INTO thread_homes(thread,after,home) VALUES(2,10,1)`,
				fmt.Sprintf(`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
    (20,'c1','',1,0,'state','{"to":"%s"}'),
    (50,'c1','',1,0,'%s','%s'),
    (60,'c1','',2,0,'turn_ended','{"outcome":"completion","background":0}'),
    (70,'c1','',1,0,'state','{"to":"closed"}')`, tc.terminal, tc.kind, tc.data))
			w := &Waker{Core: c, Scope: "c1", target: older}
			if needed, err := w.needsReader(ctx, older); err != nil || !needed {
				t.Fatalf("live interval work was lost: needed=%v, %v", needed, err)
			}
			r := newWaking(w)
			if err := r.load(ctx); err != nil {
				t.Fatal(err)
			}
			if err := r.event(ctx, turnEnd(60, worker)); err != nil {
				t.Fatal(err)
			}
			if r.ended[worker].Pos != 60 {
				t.Fatal("recovered reader did not fold preclosure end")
			}
			if home, err := w.homeOf(ctx, turnEnd(80, worker)); err != nil || home != 0 {
				t.Fatalf("later closure did not restore fallback: home=%d, %v", home, err)
			}
			exec(t, c, `UPDATE supervisor_conversation_wakes SET pos=70,retired=1 WHERE thread=1`)
			if needed, err := w.needsReader(ctx, older); err != nil || needed {
				t.Fatalf("drained replacement restarted after closure: needed=%v, %v", needed, err)
			}
		})
	}
}

func TestCompletionAfterClosureIncludesEarlierOutput(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Closed, "")
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,10,1)`,
		`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
		(20,'c1','',2,0,'text','{"text":"the worker result before closure"}'),
		(30,'c1','',1,0,'state','{"to":"closed"}'),
		(40,'c1','',2,0,'turn_ended','{"outcome":"completion"}')`)
	r := newWaking(&Waker{Core: c, Scope: "c1"})
	got, err := r.output(ctx, worker, 0, 50, 100, 40)
	if err != nil || got != "the worker result before closure" {
		t.Fatalf("fallback output=%q, %v", got, err)
	}
}

func TestStoredFallbackStaysWithOwnAfterHomeReopens(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, "")
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older})
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	r.sending = &wake{to: 20, key: fmt.Sprintf("%s~%d", WakeKey(own, 20), older), text: "pending fallback", fallback: true}
	if err := r.store(ctx); err != nil {
		t.Fatal(err)
	}
	fresh := newWaking(r.w)
	if err := fresh.load(ctx); err != nil {
		t.Fatal(err)
	}
	if id, _, err := fresh.destination(ctx); err != nil || id != own {
		t.Fatalf("reopened home stole stored fallback: %d, %v", id, err)
	}
}

type wakeSendAPI struct {
	control.API
	send func(context.Context, control.ThreadID, string) error
}

func (a wakeSendAPI) Send(ctx context.Context, id control.ThreadID, key string, _ control.Input, _ control.Busy) error {
	return a.send(ctx, id, key)
}

func TestDroppedAcceptedWakeFallsBackWithoutAnotherEvent(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, "")
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older, Log: c.Log})
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	r.sending = &wake{to: 20, key: fmt.Sprintf("%s~%d", WakeKey(older, 20), older), text: "pending wake"}
	var destinations []control.ThreadID
	r.api = wakeSendAPI{send: func(ctx context.Context, id control.ThreadID, key string) error {
		destinations = append(destinations, id)
		return c.Store.Update(ctx, func(tx *store.Tx) error {
			if _, err := tx.Accept(ctx, "send:c1\x00"+key, []byte(fmt.Sprintf(`{"thread":%d}`, id))); err != nil {
				return err
			}
			// The queued input is dropped before accepted() takes its snapshot.
			if id == older {
				_, err := tx.ExecContext(ctx, `UPDATE threads SET state='closed' WHERE id=1`)
				return err
			}
			return nil
		})
	}}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(destinations) != fmt.Sprint([]control.ThreadID{older, own}) || r.sending != nil {
		t.Fatalf("wake held without fallback: destinations=%v, pending=%v", destinations, r.sending)
	}
}

func TestOutputKeepsEarlierCompletedTurnsWithTheirReader(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Closed, "")
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,10,1),(2,40,5)`,
		`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
 (20,'c1','',2,0,'text','{"text":"earlier home result"}'),
 (25,'c1','',2,0,'turn_ended','{"outcome":"completion"}'),
 (30,'c1','',1,0,'state','{"to":"closed"}'),
 (45,'c1','',2,0,'text','{"text":"own result"}'),
 (50,'c1','',2,0,'turn_ended','{"outcome":"completion"}')`)
	for _, tc := range []struct {
		home control.ThreadID
		want string
	}{{older, "earlier home result"}, {0, "own result"}} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: tc.home})
		got, err := r.output(ctx, worker, 0, 50, 100, 50)
		if err != nil || got != tc.want {
			t.Fatalf("reader %d output=%q, %v; want %q", tc.home, got, err, tc.want)
		}
	}
}

func TestRunningTurnOutputFollowsAcceptedHomeAtItsCompletion(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, "")
	// An approved interrupt moves a worker's home before ending its running
	// turn. Output from that turn follows its end; later in-flight text does not.
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,10,1),(2,30,5),(2,42,1)`,
		`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
 (20,'c1','',2,0,'text','{"text":"before interrupt"}'),
 (40,'c1','',2,0,'turn_ended','{"outcome":"interrupted"}'),
 (45,'c1','',2,0,'text','{"text":"later in flight"}')`)
	for _, tc := range []struct {
		home control.ThreadID
		want string
	}{{0, "before interrupt"}, {older, "later in flight"}} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: tc.home})
		got, err := r.output(ctx, worker, 0, 45, 100, 40)
		if err != nil || got != tc.want {
			t.Fatalf("reader %d output=%q, %v; want %q", tc.home, got, err, tc.want)
		}
	}
}

func TestIdleHomeCursorWaitsForBatchedCheckpoint(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, "")
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older})
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	r.caught = true
	var timer *time.Timer
	t.Cleanup(func() {
		if timer != nil {
			timer.Stop()
		}
	})
	for pos := uint64(1); pos <= 20; pos++ {
		if err := r.event(ctx, control.Event{Pos: pos, Thread: worker, Kind: "text"}); err != nil {
			t.Fatal(err)
		}
		if err := r.checkpoint(ctx); err != nil {
			t.Fatal(err)
		}
		if timer == nil {
			timer = r.flush
		} else if timer != r.flush {
			t.Fatal("idle event replaced the checkpoint timer")
		}
	}
	var stored uint64
	if err := c.Store.DB.QueryRow(`SELECT pos FROM supervisor_conversation_wakes WHERE thread=1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 || r.flush == nil {
		t.Fatalf("idle events were not batched: stored=%d timer=%v", stored, r.flush != nil)
	}
	// Draining the batch durably saves the last event, without needing another.
	r.flush.Reset(0)
	<-r.flush.C
	if err := r.advance(ctx, r.read); err != nil {
		t.Fatal(err)
	}
	if r.pos != 20 {
		t.Fatalf("batch position=%d", r.pos)
	}
}
