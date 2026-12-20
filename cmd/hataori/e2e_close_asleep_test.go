package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface/fake"
)

func TestCloseAsleepPassReopensOnChatMessage(t *testing.T) {
	r := newChatRoot(t, func(cfg map[string]any) {
		cfg["idle"] = "1s"
		cfg["cleanup"] = map[string]any{"close_asleep_after": "1s"}
	})
	r.deadline = time.Now().Add(90 * time.Second)
	logged := startDaemonLog(t, r.root)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logged())
		}
	})
	r.connected(t)
	th, _, ws := r.idleThread(t, 0, "first")
	eventually(t, "age close", r.within(30*time.Second), func() bool { return r.state(t, th) == "closed" })
	if _, err := os.Stat(ws); err != nil {
		t.Fatalf("close did not retain workspace: %v", err)
	}

	r.driver.Inject(th, fake.Webhook(e2eHook), "reply resumed")
	r.posted(t, th, "resumed")
	eventually(t, "second turn", r.within(15*time.Second), func() bool { return len(r.events(t, "turn_ended", th)) == 2 })
	if len(r.events(t, "reopened", th)) != 1 {
		t.Fatal("chat input did not reopen the thread")
	}
}

func TestCloseAsleepPassFeedsRemoval(t *testing.T) {
	r := newChatRoot(t, func(cfg map[string]any) {
		cfg["idle"] = "1s"
		cfg["cleanup"] = map[string]any{"close_asleep_after": "1s", "remove_closed_after": "1s"}
	})
	r.deadline = time.Now().Add(90 * time.Second)
	logged := startDaemonLog(t, r.root)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logged())
		}
	})
	r.connected(t)
	th, _, ws := r.idleThread(t, 0, "first")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("removal refusals: %v", r.events(t, "removal_refused", th))
		}
	})
	eventually(t, "workspace in trash", r.within(45*time.Second), func() bool { _, err := os.Lstat(ws); return os.IsNotExist(err) })
	eventually(t, "removed state", r.within(5*time.Second), func() bool { return r.state(t, th) == "removed" })
	entries, err := os.ReadDir(filepath.Join(r.root, "trash"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("trash entries=%v, err=%v", entries, err)
	}
}
