package supervisor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestConversationWakeLoopCoverageStaysWithItsReader(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		recipient int
		want      int
	}{
		{"home", "hataori-wake-11-1~1", older, 1},
		{"fallback", "hataori-wake-11-5~1", own, 1},
		{"other home", "hataori-wake-99-8~8", newer, 0},
		{"own full wake", "hataori-wake-99-5", own, 0},
		{"other home fallback", "hataori-wake-99-5~8", own, 0},
		{"partial includes worker", "hataori-wake-11-1-2~1", older, 1},
		{"partial excludes worker", "hataori-wake-99-1-9~1", older, 0},
		{"malformed reader", "hataori-wake-99-1~bad", older, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			beside(t, c, control.Idle, control.Idle, control.Idle)
			exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,0,1)`)
			exec(t, c, fmt.Sprintf(`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
   (10,'c1','',2,0,'turn_started','{"by":"caller","from":"supervisor:c1","session":2,"turn":1}'),
   (11,'c1','',2,0,'turn_ended','{"by":"caller","from":"supervisor:c1","session":2,"turn":1,"outcome":"completion"}'),
   (12,'c1','',%d,0,'turn_started','{"by":"caller","key":"%s","session":1,"turn":1}')`, tc.recipient, tc.key))
			// Constructing a new guard also checks that no in-memory wake state is needed.
			for i := 0; i < 2; i++ {
				g := &LoopGuard{Core: c, Scope: "c1", Cycles: 1, Log: c.Log}
				n, _, err := g.Count(ctx, worker)
				if err != nil || n != tc.want {
					t.Fatalf("count=%d, %v; want %d", n, err, tc.want)
				}
				kept, _, err := g.Admit(ctx, "c1", []Ended{{Thread: worker, Event: turnEnd(11, worker)}})
				if err != nil || len(kept) != 1-tc.want {
					t.Fatalf("admit=%v, %v", kept, err)
				}
			}
		})
	}
}

func TestConversationWakeLoopAcceptedCoverageIsHomeSpecific(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,0,1),(2,20,8)`)
	exec(t, c, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
 (10,'c1','',2,0,'turn_started','{"by":"caller","from":"supervisor:c1","session":2,"turn":1}'),
 (11,'c1','',2,0,'turn_ended','{"by":"caller","from":"supervisor:c1","session":2,"turn":1,"outcome":"completion"}'),
 (30,'c1','',2,0,'turn_started','{"by":"caller","from":"supervisor:c1","session":2,"turn":2}'),
 (31,'c1','',2,0,'turn_ended','{"by":"caller","from":"supervisor:c1","session":2,"turn":2,"outcome":"completion"}')`)
	exec(t, c, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
 (12,'c1','',1,0,'turn_started','{"by":"caller","key":"hataori-wake-11-1~1","session":1,"turn":1}')`)
	g := &LoopGuard{Core: c, Scope: "c1", Cycles: 2, Log: c.Log}
	// An accepted queued wake is not yet in the event log. It must count only
	// the ends for the reader accepting it, even after the worker changes home.

	var notices int
	g.Tell = func(context.Context, control.ThreadID, string, string) error { notices++; return nil }
	if err := g.Woken(ctx, "c1", 31, []Ended{{Thread: worker, Event: turnEnd(31, worker)}}); err != nil || notices != 0 {
		t.Fatalf("notices=%d, %v", notices, err)
	}
	exec(t, c, `INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES
 (32,'c1','',8,0,'turn_started','{"by":"caller","key":"hataori-wake-31-8~8","session":8,"turn":1}')`)
	if n, _, err := g.Count(ctx, worker); err != nil || n != 1 {
		t.Fatalf("new home count=%d, %v; want 1", n, err)
	}
}

func TestBudgetCountsOnlyAutomaticConversationWakeTurns(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	for i, tc := range []struct {
		thread int
		key    string
		when   time.Time
	}{
		{own, "person", besideNow},
		{older, "hataori-wake-11-1~1", besideNow},
		{newer, "hataori-wake-12-8~8", besideNow},
		{own, "hataori-wake-13-5~1", besideNow},
		{older, "person", besideNow},
		{older, "hataori-wake-14-1", besideNow},
		{lookUp, "hataori-wake-15-9~9", besideNow},
		{older, "hataori-wake-16-1~1", besideNow.Add(-time.Hour)},
	} {
		exec(t, c, fmt.Sprintf(`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(%d,'c1','',%d,%d,'turn_started','{"by":"caller","key":"%s","session":%d,"turn":1}')`, 10+i, tc.thread, tc.when.UnixMilli(), tc.key, tc.thread))
	}
	b := &Budget{Core: c, Scope: "c1", Clock: at(besideNow), Zone: time.UTC, Limits: Limits{Turns: 4}, Log: c.Log}
	u, err := b.Used(ctx)
	if err != nil || u.Turns != 4 {
		t.Fatalf("turns=%d, %v; want 4", u.Turns, err)
	}
	kept, until, err := b.Admit(ctx, "c1", []Ended{{Thread: worker, Event: turnEnd(20, worker)}})
	if err != nil || len(kept) != 0 || until.IsZero() {
		t.Fatalf("budget gate kept=%v until=%v err=%v", kept, until, err)
	}
}
