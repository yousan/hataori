package supervisor

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// These are stored control facts, not agent/chat output. Three workers have
// distinct homes: conversation A, conversation B and the supervisor's own.
func loopHomeFixture(t *testing.T) *core.Core {
	t.Helper()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	exec(t, c, `INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at)
 VALUES(3,'c1','b','p','idle','ordinary','',0,0),(4,'c1','o','p','idle','ordinary','',0,0)`,
		`INSERT INTO thread_homes(thread,after,home) VALUES(2,0,1),(3,0,8)`)
	return c
}

func loopHomeEvent(t *testing.T, c *core.Core, pos uint64, thread control.ThreadID, kind, data string) {
	t.Helper()
	if _, err := c.Store.DB.Exec(`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(?,'c1','',?,0,?,?)`, pos, int64(thread), kind, data); err != nil {
		t.Fatal(err)
	}
}

func loopHomeEnd(t *testing.T, c *core.Core, pos uint64, w control.ThreadID) Ended {
	t.Helper()
	data := fmt.Sprintf(`{"by":"caller","from":"supervisor:c1","session":%d,"turn":%d,"outcome":"completion"}`, w, pos)
	loopHomeEvent(t, c, pos, w, "turn_started", data)
	loopHomeEvent(t, c, pos+1, w, "turn_ended", data)
	return Ended{Thread: w, Event: turnEnd(pos+1, w)}
}

func loopHomeWake(t *testing.T, c *core.Core, pos uint64, home control.ThreadID) {
	t.Helper()
	recipient, suffix := home, ""
	if home == 0 {
		recipient = own
	} else {
		suffix = fmt.Sprintf("~%d", home)
	}
	loopHomeEvent(t, c, pos+2, recipient, "turn_started", fmt.Sprintf(`{"by":"caller","key":"hataori-wake-%d-%d%s","session":%d,"turn":%d}`, pos+1, recipient, suffix, recipient, pos))
	loopHomeEvent(t, c, pos+3, recipient, "input", fmt.Sprintf(`{"session":%d,"turn":%d,"from":"supervisor:c1"}`, recipient, pos))
}

func loopHomeCycle(t *testing.T, c *core.Core, pos uint64, w, home control.ThreadID) Ended {
	t.Helper()
	end := loopHomeEnd(t, c, pos, w)
	loopHomeWake(t, c, pos, home)
	return end
}

// Reopen the actual SQLite store as well as discarding the guard's cache.
func reopenLoopHomeStore(t *testing.T, c *core.Core) {
	t.Helper()
	var seq int
	var name, path string
	if err := c.Store.DB.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), filepath.Dir(filepath.Dir(path)))
	if err != nil {
		t.Fatal(err)
	}
	c.Store = st
	t.Cleanup(func() { st.Close() })
}

func assertLoopHome(t *testing.T, g *LoopGuard, w control.ThreadID, cycles int, reset uint64, admitted bool) {
	t.Helper()
	ctx := context.Background()
	n, p, err := g.Count(ctx, w)
	if err != nil || n != cycles || p != reset {
		t.Fatalf("worker %d: cycles=%d reset=%d err=%v; want %d/%d", w, n, p, err, cycles, reset)
	}
	var pos uint64
	if err := g.Core.Store.DB.QueryRow(`SELECT coalesce(max(pos),0)+1 FROM events`).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	kept, _, err := g.Admit(ctx, "c1", []Ended{{Thread: w, Event: turnEnd(pos, w)}})
	if err != nil || (len(kept) == 1) != admitted {
		t.Fatalf("worker %d admitted=%v err=%v; want %v", w, kept, err, admitted)
	}
}

func TestLoopGuardPersonResetsOnlyEventTimeHomeAcrossRestart(t *testing.T) {
	ctx := context.Background()
	c := loopHomeFixture(t)
	g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	notices := 0
	g.Tell = func(_ context.Context, thread control.ThreadID, key, text string) error {
		if thread != own {
			t.Errorf("notice in %d, want own thread", thread)
		}
		notices++
		return nil
	}
	for round := 0; round < 3; round++ {
		for i, home := range []control.ThreadID{older, newer, 0} {
			w := control.ThreadID(i + 2)
			pos := uint64(10 + round*30 + i*10)
			// The accepted wake is not logged yet. Woken must use the same home reset.
			end := loopHomeEnd(t, c, pos, w)
			if kept, _, err := g.Admit(ctx, "c1", []Ended{end}); err != nil || len(kept) != 1 {
				t.Fatalf("round %d worker %d prematurely stopped: %v, %v", round, w, kept, err)
			}
			if err := g.Woken(ctx, "c1", pos+1, []Ended{end}); err != nil {
				t.Fatal(err)
			}
			loopHomeWake(t, c, pos, home)
		}
	}
	if notices != 3 {
		t.Fatalf("notices=%d, want one per stopped worker", notices)
	}
	for _, w := range []control.ThreadID{2, 3, 4} {
		assertLoopHome(t, g, w, 3, 0, false)
	}
	// Each person action resets only the workers whose home it is. Repeat with
	// a fresh store/guard before every subsequent action to exercise replay.
	for _, tc := range []struct {
		thread control.ThreadID
		kind   string
		pos    uint64
		want   [3]uint64
	}{
		{older, "input", 110, [3]uint64{110, 0, 0}},
		{newer, "answer", 120, [3]uint64{110, 120, 0}},
		{own, "input", 130, [3]uint64{110, 120, 130}},
	} {
		loopHomeEvent(t, c, tc.pos, tc.thread, tc.kind, `{"from":"chat:ann","session":20,"turn":20}`)
		for run := 0; run < 2; run++ {
			for i, reset := range tc.want {
				n := 3
				if reset > 0 {
					n = 0
				}
				assertLoopHome(t, g, control.ThreadID(i+2), n, reset, reset > 0)
			}
			reopenLoopHomeStore(t, c)
			g = &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
		}
	}
}

func TestLoopGuardHomeTransferDoesNotReattributeOldPersonInput(t *testing.T) {
	c := loopHomeFixture(t)
	loopHomeEvent(t, c, 10, older, "input", `{"from":"chat:ann"}`)
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,20,8)`)
	loopHomeEvent(t, c, 20, worker, "input", `{"from":"supervisor:c1"}`)
	for i := 0; i < 3; i++ {
		loopHomeCycle(t, c, uint64(30+i*10), worker, newer)
	}
	// Replay occurs only after the home transfer. The A input at 10 still reset
	// this worker, and a new A input at 70 must leave its B cycles stopped.
	g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	assertLoopHome(t, g, worker, 3, 10, false)
	loopHomeEvent(t, c, 70, older, "input", `{"from":"chat:ann"}`)
	for i := 0; i < 2; i++ {
		assertLoopHome(t, g, worker, 3, 10, false)
		reopenLoopHomeStore(t, c)
		g = &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	}
	loopHomeEvent(t, c, 80, newer, "answer", `{"from":"chat:ann"}`)
	assertLoopHome(t, g, worker, 0, 80, true)
}

func TestLoopGuardSyntheticInputsAndLegacyResets(t *testing.T) {
	for _, tc := range []struct {
		name, kind, data string
		thread           control.ThreadID
		reset            uint64
	}{
		{"wake", "input", `{"session":8,"turn":90,"from":"supervisor:c1"}`, newer, 0},
		{"startup", "input", `{"session":8,"turn":90,"from":"supervisor:c1"}`, newer, 0},
		{"conversation terminal", "turn_started", `{"by":"terminal","session":8,"turn":91}`, newer, 0},
		{"own terminal", "turn_started", `{"by":"terminal","session":5,"turn":91}`, own, 101},
		{"own decision", "proposal_answered", `{"outcome":"approved"}`, own, 101},
		{"conversation decision", "proposal_answered", `{"outcome":"approved"}`, newer, 0},
		{"direct worker input", "input", `{"from":"chat:ann"}`, worker, 101},
		{"direct worker answer", "answer", `{"from":"chat:ann"}`, worker, 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := loopHomeFixture(t)
			for i := 0; i < 3; i++ {
				loopHomeCycle(t, c, uint64(10+i*10), worker, newer)
			}
			exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,5,8)`)
			key := "hataori-wake-99-8~8"
			if tc.name == "startup" {
				key = StartKey
			}
			loopHomeEvent(t, c, 100, newer, "turn_started", fmt.Sprintf(`{"by":"caller","session":8,"turn":90,"key":%q}`, key))
			g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
			assertLoopHome(t, g, worker, 3, 0, false) // cache must retain the pending first-input skip
			loopHomeEvent(t, c, 101, tc.thread, tc.kind, tc.data)
			for i := 0; i < 2; i++ {
				n := 3
				if tc.reset > 0 {
					n = 0
				}
				assertLoopHome(t, g, worker, n, tc.reset, tc.reset > 0)
				reopenLoopHomeStore(t, c)
				g = &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
			}
		})
	}
}

func TestLoopGuardHeldOwnInputUsesItsDurableHomeBoundary(t *testing.T) {
	c := loopHomeFixture(t)
	// The transfer accepted at 40 records the preceding position, 39. Its held boundary
	// must see that accepted input, and survive removal of the held payload.
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,39,5)`)
	loopHomeEvent(t, c, 40, worker, "input", `{"from":"supervisor:c1"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos) VALUES('c1',40)`)
	for i := 0; i < 3; i++ {
		loopHomeCycle(t, c, uint64(50+i*20), worker, 0)
		loopHomeCycle(t, c, uint64(60+i*20), 3, newer)
	}
	// Transfer again after the held message. Replaying it must still apply to
	// worker 2 at 40, while conversation B remains untouched.
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,119,1)`)
	loopHomeEvent(t, c, 120, worker, "input", `{"from":"supervisor:c1"}`)
	for i := 0; i < 2; i++ {
		g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
		// Current reader changed, but the old reset position must be retained.
		assertLoopHome(t, g, worker, 0, 40, true)
		assertLoopHome(t, g, 3, 3, 0, false)
		reopenLoopHomeStore(t, c)
	}
}

func TestLoopGuardPersonResetUsesClosureAndReopenHistory(t *testing.T) {
	for _, state := range []control.State{control.Closed, control.Failed, control.Removed} {
		t.Run(string(state), func(t *testing.T) {
			c := loopHomeFixture(t)
			for i := 0; i < 3; i++ {
				loopHomeCycle(t, c, uint64(10+i*10), worker, older)
				loopHomeCycle(t, c, uint64(50+i*10), 3, newer)
			}
			loopHomeEvent(t, c, 80, older, "state", fmt.Sprintf(`{"to":%q}`, state))
			loopHomeEvent(t, c, 90, own, "input", `{"from":"chat:ann"}`)
			loopHomeEvent(t, c, 100, older, "session_replaced", `{}`)
			// Lookup after reopening must still classify the person action at 90
			// as an own-home reset, while B remains stopped through the restart.
			for i := 0; i < 2; i++ {
				g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
				assertLoopHome(t, g, worker, 0, 90, true)
				assertLoopHome(t, g, 3, 3, 0, false)
				reopenLoopHomeStore(t, c)
			}
			loopHomeEvent(t, c, 110, own, "input", `{"from":"chat:ann"}`)
			g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
			assertLoopHome(t, g, worker, 0, 90, true)
			loopHomeEvent(t, c, 120, older, "answer", `{"from":"chat:ann"}`)
			assertLoopHome(t, g, worker, 0, 120, true)
			assertLoopHome(t, g, 3, 3, 0, false)
		})
	}
}

func TestLoopGuardHeldOwnResetHistorySurvivesReopenAndLaterHold(t *testing.T) {
	c := loopHomeFixture(t)
	for i := 0; i < 3; i++ {
		loopHomeCycle(t, c, uint64(10+i*10), worker, older)
		loopHomeCycle(t, c, uint64(50+i*10), 3, newer)
	}
	loopHomeEvent(t, c, 80, older, "state", `{"to":"closed"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos) VALUES('c1',80)`)
	g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	assertLoopHome(t, g, worker, 0, 80, true)
	// The next held own input no longer matches worker 2's reopened home.
	loopHomeEvent(t, c, 90, older, "session_replaced", `{}`)
	loopHomeEvent(t, c, 100, own, "turn_ended", `{"outcome":"failure"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos) VALUES('c1',100)`)
	for i := 0; i < 2; i++ {
		assertLoopHome(t, g, worker, 0, 80, true)
		assertLoopHome(t, g, 3, 3, 0, false)
		reopenLoopHomeStore(t, c)
		g = &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	}
	loopHomeEvent(t, c, 120, older, "state", `{"to":"closed"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos) VALUES('c1',120)`)
	assertLoopHome(t, g, worker, 0, 120, true)
	reopenLoopHomeStore(t, c)
	g = &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	assertLoopHome(t, g, worker, 0, 120, true)
}

func TestLoopGuardHeldOwnResetPrecedesNextAcceptedHome(t *testing.T) {
	c := loopHomeFixture(t)
	// Worker 4 is still own-home when the held message is written after 40.
	loopHomeEvent(t, c, 40, own, "turn_ended", `{"outcome":"failure"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos) VALUES('c1',40)`)
	// The next accepted confined send records after=40, then input at 41.
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(4,40,1)`)
	loopHomeEvent(t, c, 41, 4, "input", `{"from":"supervisor:c1"}`)
	for i := 0; i < 2; i++ {
		g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
		assertLoopHome(t, g, 4, 0, 40, true)
		reopenLoopHomeStore(t, c)
	}
}

// A message held in a conversation during the usage limit resets the
// workers whose home that conversation was at its boundary, and no other
// worker, as the own thread's does for its workers (#3013). Two threads may
// hold at one position; a boundary kept before threads were recorded is
// the own thread's.
func TestLoopGuardHeldConversationInputResetsOnlyItsHome(t *testing.T) {
	c := loopHomeFixture(t)
	for i := 0; i < 3; i++ {
		loopHomeCycle(t, c, uint64(10+i*30), worker, older)
		loopHomeCycle(t, c, uint64(20+i*30), 3, newer)
		loopHomeCycle(t, c, uint64(30+i*30), 4, 0)
	}
	loopHomeEvent(t, c, 100, own, "turn_ended", `{"outcome":"failure"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos,thread) VALUES('c1',100,8)`)
	g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	assertLoopHome(t, g, 3, 0, 100, true)
	assertLoopHome(t, g, worker, 3, 0, false)
	assertLoopHome(t, g, 4, 3, 0, false)
	// Conversation A, of a lower id, holds at the same position after the
	// guard read B's for each worker.
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos,thread) VALUES('c1',100,1)`)
	assertLoopHome(t, g, worker, 0, 100, true)
	assertLoopHome(t, g, 3, 0, 100, true)
	assertLoopHome(t, g, 4, 3, 0, false)
	for i := 0; i < 2; i++ {
		reopenLoopHomeStore(t, c)
		g = &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
		assertLoopHome(t, g, worker, 0, 100, true)
		assertLoopHome(t, g, 3, 0, 100, true)
		assertLoopHome(t, g, 4, 3, 0, false)
	}
	// A boundary kept before threads were recorded is the own thread's.
	loopHomeEvent(t, c, 110, own, "turn_ended", `{"outcome":"failure"}`)
	exec(t, c, `INSERT INTO supervisor_held_resets(scope,pos,thread) VALUES('c1',110,0)`)
	assertLoopHome(t, g, 4, 0, 110, true)
	assertLoopHome(t, g, worker, 0, 100, true)
	assertLoopHome(t, g, 3, 0, 100, true)
}

func TestLoopGuardTerminalPromptPairRetainsLegacyScope(t *testing.T) {
	for _, tc := range []struct {
		name    string
		thread  control.ThreadID
		started bool
		want    uint64
	}{
		{"conversation new turn", older, true, 0},
		{"conversation running turn", older, false, 0},
		{"own new turn", own, true, 101},
		{"own running turn", own, false, 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := loopHomeFixture(t)
			// Worker 2 belongs to a conversation, so an own terminal prompt must
			// retain the scope-wide exception rather than use home matching.
			for i := 0; i < 3; i++ {
				loopHomeCycle(t, c, uint64(10+i*10), worker, older)
			}
			if tc.started {
				loopHomeEvent(t, c, 100, tc.thread, "turn_started", `{"by":"terminal","session":8,"turn":100}`)
			}
			loopHomeEvent(t, c, 101, tc.thread, "input", `{"via":"terminal","principal":"owner","text":"typed prompt","session":8,"turn":100}`)
			for i := 0; i < 2; i++ {
				g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
				n := 3
				if tc.want > 0 {
					n = 0
				}
				assertLoopHome(t, g, worker, n, tc.want, tc.want > 0)
				reopenLoopHomeStore(t, c)
			}
		})
	}
}
