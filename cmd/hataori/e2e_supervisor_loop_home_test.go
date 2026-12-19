package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire"
)

// Real daemon/control connections with fake agents and chat verify that a
// stopped worker wakes again only after a person speaks in its own home.
func TestConversationHomeLoopPersonReset(t *testing.T) {
	f := newSvTalks(t, "act", budget(0, 0, 0))
	ctx := context.Background()
	homes := []control.ThreadID{f.talk(t, "loop-a"), f.talk(t, "loop-b")}
	workers := make([]control.ThreadID, 2)
	turns := []int{0, 0}
	send := func(i int) uint64 {
		t.Helper()
		api, err := wire.DialToken(f.wt.r.root, tokenOf(t, f.wt.r.root, homes[i]))
		if err != nil {
			t.Fatal(err)
		}
		defer api.Close()
		key := fmt.Sprintf("loop-%d-%d", i, turns[i])
		in := control.Input{Text: "reply worker result"}
		if workers[i] == 0 {
			workers[i], err = api.Start(ctx, control.StartRequest{Scope: "c1", Key: key, Repo: f.wt.repo, Input: in})
		} else {
			err = api.Send(ctx, workers[i], key, in, control.Refuse)
		}
		if err != nil {
			t.Fatal(err)
		}
		turns[i]++
		return f.wt.ended(t, workers[i], turns[i])
	}
	for round := 1; round <= 3; round++ {
		for i, home := range homes {
			send(i)
			f.wt.settle(t, "home's covering wake", func() bool { return len(f.wt.wakes(t, home)) >= round })
			f.wt.woken(t, f.owner, home, round)
		}
	}
	eventually(t, "both loop stops in the own thread", 10*time.Second, func() bool { return len(f.wt.loopNotices(f.sv)) == 2 })
	// Wait for actual reader processing, then drain quiet timers before checking
	// absence. A worker turn is allowed to end even when its wake is dropped.
	stopped := func(i int) {
		t.Helper()
		before := len(f.wt.wakes(t, homes[i]))
		pos := send(i)
		eventually(t, "home reader processed the stopped end", 10*time.Second, func() bool {
			f.wt.clock().advance(30 * time.Second)
			var read uint64
			return f.wt.db.QueryRow(`SELECT pos FROM supervisor_conversation_wakes WHERE scope='c1' AND thread=?`, homes[i]).Scan(&read) == nil && read >= pos
		})
		f.wt.settle(t, "stopped home stays quiet", func() bool { return true })
		if got := len(f.wt.wakes(t, homes[i])); got != before {
			t.Fatalf("home %d woke %d times, want %d", homes[i], got, before)
		}
	}
	stopped(0)
	stopped(1)
	// A person in B does not revive A; an own-thread message does not either.
	sendAndRead(t, f.owner, homes[1], "person-b", "reply looked at B")
	stopped(0)
	sendAndRead(t, f.owner, f.sv.ID, "person-own", "reply looked at own")
	stopped(0)
	f.restart(t)
	stopped(0)
	// B's home message permits another B wake after the daemon restart.
	send(1)
	f.wt.settle(t, "B wakes after its person message", func() bool { return len(f.wt.wakes(t, homes[1])) == 4 })
	f.wt.woken(t, f.owner, homes[1], 4)
	stopped(0)
	sendAndRead(t, f.owner, homes[0], "person-a", "reply looked at A")
	send(0)
	f.wt.settle(t, "A wakes after its own person message", func() bool { return len(f.wt.wakes(t, homes[0])) == 4 })
	wakes := f.wt.woken(t, f.owner, homes[0], 4)
	if !strings.Contains(wakes[3], fmt.Sprintf("\nThread %d: ", workers[0])) {
		t.Fatalf("A's wake omitted its worker: %q", wakes[3])
	}
	if got := len(f.wt.loopNotices(f.sv)); got != 2 {
		t.Fatalf("duplicate stop notices after restart: %d", got)
	}
}
