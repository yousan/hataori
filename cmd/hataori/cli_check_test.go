package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// A fake Claude Code CLI, the real adapter, the runner's check and the
// durable owner outbox together (#2191): a version with captures tells
// nothing; one without tells the owner once, also after a restart; a change
// to another version without captures tells once more. No session starts.
func TestUncheckedCLIVersionTellsOwnerOnce(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cli, reads := filepath.Join(root, "claude"), filepath.Join(root, "reads")
	setVersion := func(version string) {
		t.Helper()
		script := "#!/bin/sh\necho x >> '" + reads + "'\nif [ \"$1\" = --version ]; then printf '%s\\n' '" + version + " (Claude Code)'; exit 0; fi\nexit 97\n"
		tmp := cli + ".new"
		if err := os.WriteFile(tmp, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, cli); err != nil {
			t.Fatal(err)
		}
	}
	readCount := func() int {
		b, _ := os.ReadFile(reads)
		return strings.Count(string(b), "x\n")
	}
	// More reads than now: the check ran again since.
	moreReads := func(what string) {
		t.Helper()
		from := readCount()
		eventually(t, what, 5*time.Second, func() bool { return readCount() >= from+3 })
	}
	settings, _ := json.Marshal(claudecode.Config{Command: cli})
	ad, err := claudecode.New(settings)
	if err != nil {
		t.Fatal(err)
	}
	driver := fakesurface.New()
	directory := people.New([]people.Person{{Name: "owner", IDs: []string{"chat:owner"}}}, "owner", nil)
	fe := &chat.FrontEnd{Name: "chat", Driver: driver, People: directory, Log: slog.Default(),
		Outbox: &chat.Outbox{Store: st, Client: "chat", Driver: driver, Retry: time.Millisecond}}
	postCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); fe.Outbox.Run(postCtx) }()
	defer func() { cancel(); <-done }()
	dm, err := driver.OpenDirect(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	posts := func() []surface.Message {
		var p []surface.Message
		for _, call := range driver.Calls(dm) {
			if call.Op == fakesurface.OpPost {
				p = append(p, call.Message)
			}
		}
		return p
	}
	queued := func() int {
		var n int
		if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_outbox`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	start := func() func() {
		r := &runner.Runner{Root: root, Store: st, Log: slog.Default(), Adapters: map[string]agent.Adapter{claudecode.Name: ad},
			CLICheckEvery: 10 * time.Millisecond}
		return startVersionNotices(ctx, r, []*chat.FrontEnd{fe}, time.Second)
	}

	setVersion("2.1.341")
	stop := start()
	moreReads("reads of a checked version")
	if n := queued(); n != 0 {
		t.Fatalf("a checked version queued %d notices", n)
	}

	setVersion("2.1.999")
	eventually(t, "the unchecked version's notice", 5*time.Second, func() bool { return len(posts()) == 1 })
	moreReads("reads after the notice")
	stop()
	stop = start() // a restart reads the same version
	moreReads("reads after a restart")
	if p := posts(); len(p) != 1 || queued() != 1 {
		t.Fatalf("owner got %d notices, %d queued; want one", len(p), queued())
	}
	for _, want := range []string{claudecode.Name, "2.1.999", "nothing you need to do now", (&claudecode.Adapter{}).NewestChecked()} {
		if !strings.Contains(posts()[0].Text, want) {
			t.Errorf("notice %q lacks %q", posts()[0].Text, want)
		}
	}

	setVersion("2.1.998")
	eventually(t, "the next unchecked version's notice", 5*time.Second, func() bool { return len(posts()) == 2 })
	moreReads("reads after the second notice")
	stop()
	if p := posts(); len(p) != 2 || queued() != 2 || !strings.Contains(p[1].Text, "2.1.998") {
		t.Fatalf("owner got %+v; want a second notice naming 2.1.998", p)
	}
}
