package main

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire"
)

// hataori thread shows what the supervisor's last turn did: its tool calls
// and its tokens, split, as the fake agent reported them (#2147).
func TestThreadShowsTheSupervisorsLastTurnCost(t *testing.T) {
	t.Parallel()
	r, _ := svRoot(t, true)
	stop := runDaemon(t, r.root)
	defer stop()
	owner, err := wire.Dial(r.root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	sv := supervisorThread(t, owner, "c1", control.Idle)
	sendAndRead(t, owner, sv.ID, "cost", "tool read_file 1ms\ntool list_files 1ms\ntool read_file 1ms\nusage 120 30 4000 50 0 0\nreply done")
	code, out, errOut := cli(t, "thread", "--root", r.root, strconv.FormatInt(int64(sv.ID), 10))
	if code != 0 {
		t.Fatalf("thread: exit %d, %s", code, errOut)
	}
	var l line
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatalf("thread: %v: %s", err, out)
	}
	want := control.TurnCost{Tools: 3, Input: 120, CacheRead: 4000, CacheWrite: 50, Output: 30}
	if l.LastTurn == nil || *l.LastTurn != want {
		t.Fatalf("last_turn %+v, want %+v: %s", l.LastTurn, want, out)
	}
}
