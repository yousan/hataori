package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/workspace"
)

// The fake records the exact input handed to it. File-change context must
// precede the person's message without entering the public input event.
func TestConversationSharedMemoryContext(t *testing.T) {
	record := t.TempDir()
	f := newSvTalks(t, "", recordIn(record))
	a, b := f.talk(t, "memory-a"), f.talk(t, "memory-b")
	writes(t, f.owner, a, "memory-write", toolScript(t, supervisor.ToolWrite, map[string]any{"path": "notes/plan.md", "text": "Ship the fix.\n"}))
	send := func(id control.ThreadID, key string, changed bool) {
		t.Helper()
		text := "reply " + key
		sendAndRead(t, f.owner, id, key, text)
		var got string
		for _, start := range starts(t, record) {
			for _, in := range start.Inputs {
				if strings.HasSuffix(in, text) {
					got = in
				}
			}
		}
		if got == "" || strings.Contains(got, "notes/plan.md") != changed || !strings.HasSuffix(got, text) {
			t.Fatalf("changed=%v, agent got %q", changed, got)
		}
		for _, in := range inputsOf(t, f.owner, id) {
			if in["text"] == text && strings.Contains(fmt.Sprint(in), "notes/plan.md") {
				t.Fatalf("context entered input event: %v", in)
			}
		}
	}
	send(b, "memory-b-first", true)
	send(b, "memory-b-second", false)
	send(a, "memory-a-own", false)
	wake := func(n int, key string, changed bool) {
		t.Helper()
		_, pos := f.wt.worker(t, f.owner, "c1", key, "reply worker")
		f.wt.read(t, pos)
		f.wt.quiet(t)
		got := f.wt.woken(t, f.owner, f.sv.ID, n)
		if strings.Contains(got[n-1], "notes/plan.md") != changed {
			t.Fatalf("own wake changed=%v: %q", changed, got[n-1])
		}
		f.wt.read(t, f.wt.ended(t, f.sv.ID, n+1))
	}
	wake(1, "memory-worker-first", true)
	wake(2, "memory-worker-next", false)
	f.restart(t)
	send(b, "memory-after-restart", false)
	writes(t, f.owner, a, "memory-edit", toolScript(t, supervisor.ToolEdit, map[string]any{"path": "notes/plan.md", "old": "Ship", "new": "Review"}))
	send(b, "memory-after-edit", true)
}

// Capture exact fake-agent inputs, including any prefix. Forty pre-existing
// notes used to leak into both the first and second input of every session.
func TestConversationExistingNotesUnchangedGolden(t *testing.T) {
	record := t.TempDir()
	f := newSvTalks(t, "", recordIn(record))
	dir := workspace.ScopePath(f.wt.r.root, "c1")
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		if err := os.WriteFile(filepath.Join(dir, "notes", fmt.Sprintf("n%02d.md", i)), []byte("existing\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const text = "reply unchanged notes"
	id, err := f.as(people.Join(fakeSurface, svCaller), "baseline", text)
	if err != nil {
		t.Fatal(err)
	}
	f.wt.ended(t, id, 1)
	check := func(want int) {
		t.Helper()
		count := 0
		for _, start := range starts(t, record) {
			for _, input := range start.Inputs {
				if strings.HasSuffix(input, text) {
					count++
					name := "memory-unchanged.txt"
					if count == 3 {
						// Main's lost-session chat summary remains part of the
						// replacement input; file-change context must add nothing.
						name = "memory-replacement-unchanged.txt"
					}
					goldenOwn(t, name, input)
				}
			}
		}
		if count != want {
			t.Fatalf("captured %d unchanged inputs, want %d", count, want)
		}
	}
	check(1)
	sendAndRead(t, f.owner, id, "baseline-second", text)
	check(2)
	old, conversation, _, _ := f.wt.conversation(t, id)
	if slept, _, err := f.wt.waker.Sleep(context.Background(), id); err != nil || !slept {
		t.Fatalf("sleep fixture session: %v %v", slept, err)
	}
	// Remove only this fake agent's retention marker, provoking CannotResume.
	var retention string
	for _, start := range starts(t, record) {
		if dir, ok := start.value("--conversations"); ok {
			retention = dir
		}
	}
	if retention == "" || conversation == "" {
		t.Fatal("missing fixture retention marker")
	}
	if err := os.Remove(filepath.Join(retention, conversation)); err != nil {
		t.Fatal(err)
	}
	sendAndRead(t, f.owner, id, "baseline-replacement", text)
	current, _, _, _ := f.wt.conversation(t, id)
	if current == old {
		t.Fatal("fixture did not replace the lost session")
	}
	check(3)
	sendAndRead(t, f.owner, id, "baseline-replacement-second", text)
	check(4)
	f.restart(t)
	sendAndRead(t, f.owner, id, "baseline-restarted", text)
	check(5)
}

func TestConversationAndWakeContinueThroughNotesOverflow(t *testing.T) {
	record := t.TempDir()
	f := newSvTalks(t, "", recordIn(record))
	a, b := f.talk(t, "overflow-a"), f.talk(t, "overflow-b")
	writes(t, f.owner, a, "overflow-plan", toolScript(t, supervisor.ToolWrite, map[string]any{"path": "notes/plan.md", "text": "before"}))
	sendAndRead(t, f.owner, b, "overflow-baseline", "reply baseline")
	dir := workspace.ScopePath(f.wt.r.root, "c1")
	for i := range 2000 {
		if err := os.WriteFile(filepath.Join(dir, "notes", fmt.Sprintf("n%04d.md", i)), []byte("note"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The human can still reach the session, and a permitted non-growing
	// daemon file edit still works while comparisons are unavailable.
	sendAndRead(t, f.owner, a, "overflow-live", "reply still reachable")
	writes(t, f.owner, a, "overflow-edit", toolScript(t, supervisor.ToolEdit, map[string]any{"path": "notes/plan.md", "old": "before", "new": "during"}))
	input := func(key string) string {
		t.Helper()
		text := "reply " + key
		sendAndRead(t, f.owner, b, key, text)
		for _, start := range starts(t, record) {
			for _, got := range start.Inputs {
				if strings.HasSuffix(got, text) {
					return got
				}
			}
		}
		t.Fatal("input was not captured")
		return ""
	}
	if got := input("overflow-pending"); !strings.Contains(got, "not compared") {
		t.Fatalf("missing overflow diagnostic: %q", got)
	}
	wake := func(n int) string {
		t.Helper()
		_, pos := f.wt.worker(t, f.owner, "c1", fmt.Sprint("overflow-worker-", n), "reply worker")
		f.wt.read(t, pos)
		f.wt.quiet(t)
		got := f.wt.woken(t, f.owner, f.sv.ID, n)
		f.wt.read(t, f.wt.ended(t, f.sv.ID, n+1))
		return got[n-1]
	}
	if got := wake(1); !strings.Contains(got, "not compared") {
		t.Fatalf("wake lost overflow diagnostic: %q", got)
	}
	for i := range 2000 {
		if err := os.Remove(filepath.Join(dir, "notes", fmt.Sprintf("n%04d.md", i))); err != nil {
			t.Fatal(err)
		}
	}
	if got := input("overflow-recovered"); !strings.Contains(got, "notes/plan.md") || strings.Contains(got, "not compared") {
		t.Fatalf("recovered input: %q", got)
	}
	if got := input("overflow-no-repeat"); got != "reply overflow-no-repeat" {
		t.Fatalf("unchanged recovered input: %q", got)
	}
	if got := wake(2); !strings.Contains(got, "notes/plan.md") || strings.Contains(got, "not compared") {
		t.Fatalf("recovered wake: %q", got)
	}
	if got := wake(3); strings.Contains(got, "notes/plan.md") || strings.Contains(got, "not compared") {
		t.Fatalf("repeat recovered wake: %q", got)
	}
}
