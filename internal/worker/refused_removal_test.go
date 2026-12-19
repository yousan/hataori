package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/workerproto"
)

func TestRefusedRemovalWorkspaceTransfersAndRestarts(t *testing.T) {
	f := newWorkspaceFixture(t)
	f.options.Now = time.Now
	f.r.options.Now = time.Now
	f.workspace = f.clone()
	dir, err := f.r.ownedWorkspace(f.target, f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "only-copy.txt")
	if err := os.WriteFile(marker, []byte("untracked work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if rec := f.receipt(f.removal(f.workspace)); rec.State != "refused" || rec.Refusal.Code != "proof_refused" {
		t.Fatalf("want proof refusal: %+v", rec)
	}
	var trash string
	var history trashRecord
	for _, tr := range f.r.state.Trashes {
		trash = tr.Handle
		history = *tr
	}
	assertRefusedHistory := func(target workerproto.Target, phase string) {
		t.Helper()
		for _, op := range []string{"restore", "acknowledge", "purge"} {
			code := "wrong_target"
			if phase == "before" {
				code = "not_ready"
				if op == "purge" {
					code = "denied"
				}
			}
			reply := f.call(f.request(op, phase+"-"+op, &target, workerproto.Trash{Trash: trash}))
			if reply.Kind == "refusal" {
				refused(t, reply, code)
			} else {
				var rec workerproto.Receipt
				if err := json.Unmarshal(reply.Body, &rec); err != nil {
					t.Fatal(err)
				}
				if rec.State != "refused" || rec.Refusal == nil || rec.Refusal.Code != code {
					t.Fatalf("historical trash authorized %s: %+v", op, rec)
				}
			}
		}
		tr := f.r.state.Trashes[workspaceKey(f.target, trash)]
		if *tr != history {
			t.Fatalf("refused history changed: %+v", tr)
		}
	}
	assertRefusedHistory(f.target, "before")
	if rec := f.receipt(f.startRequest()); rec.State != "complete" {
		t.Fatal(rec)
	}
	f.waitReady()
	if rec := f.receipt(f.input("exit", "natural-exit")); rec.State != "complete" {
		t.Fatal(rec)
	}
	run := f.r.state.Runs[targetKey(f.target)]
	eventually(t, "fixture host natural exit", func() bool { return f.r.ended(run) })
	if rec := f.receipt(f.request("end_host", "confirm-exit", &f.target, workerproto.Empty{})); rec.State != "complete" {
		t.Fatal(rec)
	}
	previous := f.target
	next := workerproto.Target{Thread: previous.Thread, Session: "next-session", Run: "next-run"}
	if rec := f.receipt(f.request("prepare", "next-prepare", &next, workerproto.Prepare{Policy: []string{}})); rec.State != "complete" {
		t.Fatal(rec)
	}
	if rec := f.receipt(f.request("bind_workspace", "next-bind", &next, workerproto.BindWorkspace{Previous: previous, Workspace: f.workspace})); rec.State != "complete" {
		t.Fatal(rec)
	}
	f.restart()
	if _, err := f.r.ownedWorkspace(next, f.workspace); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.ownedWorkspace(previous, f.workspace); err == nil {
		t.Fatal("historical trash granted old workspace authority")
	}
	assertRefusedHistory(previous, "after-old")
	assertRefusedHistory(next, "after-new")
	after, err := os.Stat(dir)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("workspace identity changed: %v", err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "untracked work\n" {
		t.Fatalf("work changed: %q %v", b, err)
	}
	f.restart()
}

// These are journal-validation fixtures, not captured agent output.
func TestActiveTrashStillRequiresWorkspaceIdentity(t *testing.T) {
	for _, state := range []string{"removing", "retained", "purging"} {
		for _, change := range []string{"missing", "target", "device", "inode"} {
			t.Run(state+"/"+change, func(t *testing.T) {
				f := newWorkspaceFixture(t)
				handle := f.clone()
				key := workspaceKey(f.target, handle)
				w := f.r.state.Workspaces[key]
				tr := &trashRecord{Target: f.target, Handle: "trash-test", Workspace: handle, Device: w.Device, Inode: w.Inode, State: state, RemovedMS: f.now.UnixMilli()}
				f.r.state.Trashes[workspaceKey(f.target, tr.Handle)] = tr
				switch change {
				case "missing":
					delete(f.r.state.Workspaces, key)
				case "target":
					w.Target.Run = "other-run"
				case "device":
					w.Device++
				case "inode":
					w.Inode++
				}
				if change != "missing" {
					f.r.state.Workspaces[key] = w
				}
				if err := f.r.recoverWorkspaces(); err == nil || !strings.Contains(err.Error(), "invalid trash workspace identity") {
					t.Fatalf("active trash accepted %s identity: %v", change, err)
				}
			})
		}
	}
}
