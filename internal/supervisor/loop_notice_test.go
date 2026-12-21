package supervisor

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// The stop notice names the threads where a person's message lets the stopped
// worker wake the supervisor again: the worker's thread, and its effective
// home. That is the conversation's number, and not the supervisor's own
// thread, where the notice is posted; or here when the home is that thread.
// The notice keeps its key, hataori-loop-<W>-<reset>, so it is told once
// per stop across restarts.
func TestLoopGuardNoticeNamesTheHome(t *testing.T) {
	ctx := context.Background()
	c := loopHomeFixture(t)
	g := &LoopGuard{Core: c, Scope: "c1", Cycles: 3, Log: c.Log}
	var told []string
	g.Tell = func(_ context.Context, thread control.ThreadID, key, text string) error {
		if thread != own {
			t.Errorf("notice %q in thread %d, want own thread %d", key, thread, own)
		}
		told = append(told, key+"\x00"+text)
		return nil
	}
	// Worker 2's home is the conversation older, thread 4's home is the
	// supervisor's own thread. Each stops after three cycles.
	for round := 0; round < 3; round++ {
		for _, tc := range []struct {
			w, home control.ThreadID
			pos     uint64
		}{
			{worker, older, uint64(10 + round*30)},
			{4, 0, uint64(20 + round*30)},
		} {
			// The accepted wake is not logged yet: Admit sees the wakes of the
			// earlier rounds, Woken the one this round accepts.
			end := loopHomeEnd(t, c, tc.pos, tc.w)
			if kept, _, err := g.Admit(ctx, "c1", []Ended{end}); err != nil || len(kept) != 1 {
				t.Fatalf("round %d: worker %d prematurely stopped: %v, %v", round, tc.w, kept, err)
			}
			if err := g.Woken(ctx, "c1", end.Event.Pos, []Ended{end}); err != nil {
				t.Fatal(err)
			}
			loopHomeWake(t, c, tc.pos, tc.home)
		}
	}
	byKey := map[string]string{}
	for _, line := range told {
		key, text, _ := strings.Cut(line, "\x00")
		if _, dup := byKey[key]; dup {
			t.Errorf("notice %q told twice in one run", key)
		}
		byKey[key] = text
	}
	if len(told) != 2 {
		t.Fatalf("told %d notices, want one per stopped worker: %v", len(told), told)
	}
	// The notice's key names the worker and the reset before it stopped.
	conv := byKey[fmt.Sprintf("%s%d-%d", LoopKeyPrefix, worker, 0)]
	ownText := byKey[fmt.Sprintf("%s%d-%d", LoopKeyPrefix, control.ThreadID(4), 0)]
	if conv == "" || ownText == "" {
		t.Fatalf("keys %v, want hataori-loop-%d-0 and hataori-loop-4-0", told, worker)
	}
	// A worker whose home is a conversation is told where that conversation
	// is, and nobody is told to reply in the supervisor's own thread.
	if !strings.Contains(conv, fmt.Sprintf("thread #%d", older)) {
		t.Errorf("notice names no conversation thread: %q", conv)
	}
	if strings.Contains(conv, "here") || strings.Contains(conv, fmt.Sprintf("thread #%d", own)) {
		t.Errorf("notice for a conversation home suggests the own thread: %q", conv)
	}
	if !strings.Contains(conv, fmt.Sprintf("thread #%d", worker)) {
		t.Errorf("notice for a conversation home does not name the worker's thread: %q", conv)
	}
	// A worker whose home is the supervisor's own thread is told to reply in
	// the worker's thread or here.
	if !strings.Contains(ownText, "here") || !strings.Contains(ownText, fmt.Sprintf("thread #%d", control.ThreadID(4))) {
		t.Errorf("notice for an own home names neither here nor the thread: %q", ownText)
	}
	// Once per stop: further turn ends of a stopped worker tell nobody.
	end := loopHomeEnd(t, c, 200, worker)
	if kept, _, err := g.Admit(ctx, "c1", []Ended{end}); err != nil || len(kept) != 0 {
		t.Fatalf("worker %d woke the supervisor after it stopped: %v, %v", worker, kept, err)
	}
	if len(told) != 2 {
		t.Errorf("told %d notices, want one per stop: %v", len(told), told)
	}
}
