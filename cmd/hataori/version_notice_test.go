package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// Exercise the actual adapter refusal, runner and durable owner outbox together.
// Only disposable files and CLI probe fixtures run; no real CLI login, provider,
// bubblewrap, session host or tmux is started.
func TestConfinedVersionRefusalTellsOwnerOnce(t *testing.T) {
	for _, other := range []string{"no-owner-identity", "permanent-direct-failure", "direct-timeout"} {
		t.Run(other, func(t *testing.T) { testConfinedVersionRefusalTellsOwnerOnce(t, other) })
	}
}

func testConfinedVersionRefusalTellsOwnerOnce(t *testing.T, other string) {
	if runtime.GOOS != "linux" {
		t.Skip("the verified confined Codex launch is Linux-only")
	}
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
	version, err := os.ReadFile("../../internal/agent/codex/testdata/0.163.0/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	verified, _, _ := strings.Cut(string(version), "\n")
	// Explicit fault injection into the real captured --version line.
	installed := strings.Replace(verified, "0.163.0", "0.172.0", 1)
	cli := filepath.Join(root, "codex")
	writeVersion := func(output string) {
		t.Helper()
		quoted := "'" + strings.ReplaceAll(output, "'", "'\\''") + "'"
		script := "#!/bin/sh\nif [ \"$1\" = --version ]; then printf '%s\\n' " + quoted + "; exit 0; fi\nexit 97\n"
		if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeVersion(installed)
	// LookPath requires this executable, but the refusal must never run it.
	if err := os.WriteFile(filepath.Join(root, "bwrap"), []byte("#!/bin/sh\nexit 98\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	// Even a mistaken authentication lookup must stay in the fixture.
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", root)
	settings, _ := json.Marshal(codex.Config{Command: cli})
	ad, err := codex.New(settings)
	if err != nil {
		t.Fatal(err)
	}
	driver := fakesurface.New()
	ids := []string{"chat:owner"}
	var otherDriver surface.Driver = fakesurface.New()
	if other != "no-owner-identity" {
		ids = append(ids, "other:owner")
		if other == "direct-timeout" {
			otherDriver = versionTimeoutDriver{Driver: otherDriver}
		} else {
			otherDriver.(*fakesurface.Driver).Fail(fakesurface.OpOpenDirect, 1000, nil)
		}
	}
	directory := people.New([]people.Person{{Name: "owner", IDs: ids}}, "owner", nil)
	otherFront := &chat.FrontEnd{Name: "other", Driver: otherDriver, People: directory, Log: slog.Default(),
		Outbox: &chat.Outbox{Store: st, Client: "other", Driver: otherDriver}}
	front := func() *chat.FrontEnd {
		return &chat.FrontEnd{Name: "chat", Driver: driver, People: directory, Log: slog.Default(),
			Outbox: &chat.Outbox{Store: st, Client: "chat", Driver: driver, Retry: time.Millisecond}}
	}
	fe := front()
	newRunner := func() *runner.Runner {
		return &runner.Runner{Root: root, Store: st, Log: slog.Default(), Adapters: map[string]agent.Adapter{codex.Name: ad},
			Confine: func(context.Context, runner.ConfinedLaunch) (runner.Confined, error) { return runner.Confined{}, nil }}
	}
	r := newRunner()
	configureVersionNotices(r, []*chat.FrontEnd{fe}, 250*time.Millisecond)
	for id := 1; id <= 5; id++ {
		for _, q := range []string{
			fmt.Sprintf(`INSERT INTO threads (id,scope,key,started_by,state,confined,created_at,updated_at) VALUES (%d,'s','t%d','owner','creating',1,0,0)`, id, id),
			fmt.Sprintf(`INSERT INTO sessions (id,thread_id,agent,state,created_at,updated_at) VALUES (%d,%d,'codex','creating',0,0)`, id, id),
		} {
			if _, err := st.DB.ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
	}
	refused := func(err error) {
		t.Helper()
		var mismatch *agent.UnverifiedVersionError
		if !errors.As(err, &mismatch) || mismatch.Agent != codex.Name || mismatch.Installed != installed || mismatch.Verified != verified {
			t.Fatalf("expected version refusal, got %v", err)
		}
	}
	l := core.Launch{Session: 1, Thread: 1, Agent: codex.Name, Model: "gpt-6-luna", Dir: root}
	refused(r.Start(ctx, l))
	writeVersion(installed + "\nchanging wrapper banner")
	refused(r.Start(ctx, l)) // Retry of the same launch.
	l.Session, l.Thread = 2, 2
	refused(r.Start(ctx, l)) // Another confined thread shares the outage.
	// Reconstruct the notification front end against the same durable store.
	fe = front()
	configureVersionNotices(r, []*chat.FrontEnd{fe}, 250*time.Millisecond)
	spec, _ := json.Marshal(struct {
		Agent string
		Spec  agent.Spec
	}{codex.Name, agent.Spec{Dir: root, StateDir: runner.StateDir(root, 3), Model: "gpt-6-luna"}})
	if _, err := st.DB.ExecContext(ctx, `UPDATE sessions SET spec=?,agent_session_id='native-session',launch=2 WHERE id=3`, string(spec)); err != nil {
		t.Fatal(err)
	}
	refused(r.Resume(ctx, 3, core.FirstInput{})) // The wake/resume refusal uses the same notice.
	// Unrelated confinement failures must not be described as version outages.
	l.Model = "unverified-model"
	if err := r.Start(ctx, l); err == nil {
		t.Fatal("unverified model was launched")
	}
	if ordinary, err := ad.Launch(agent.Spec{Dir: root}); err != nil || ordinary.Confined {
		t.Fatalf("ordinary worker launch changed: %+v, %v", ordinary, err)
	}
	var episodes int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_version_outages`).Scan(&episodes); err != nil || episodes != 1 {
		t.Fatalf("recorded %d episodes, want one: %v", episodes, err)
	}
	postCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); fe.Outbox.Run(postCtx) }()
	defer func() { cancel(); <-done }()
	dm, err := driver.OpenDirect(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	// The first live OpenDirect fails. The launch already returned; the
	// persisted pending notice must be retried without another launch.
	driver.Fail(fakesurface.OpOpenDirect, 1, nil)
	// Put the unhealthy service first: exhausting its attempt deadline must
	// not hand an expired context to the reachable service that follows it.
	stopNotices := startVersionNotices(ctx, r, []*chat.FrontEnd{otherFront, fe}, 250*time.Millisecond)
	defer func() { stopNotices() }()
	eventually(t, "version refusal DM", 5*time.Second, func() bool {
		for _, call := range driver.Calls(dm) {
			if call.Op == fakesurface.OpPost {
				return true
			}
		}
		return false
	})
	var posts []surface.Message
	for _, call := range driver.Calls(dm) {
		if call.Op == fakesurface.OpPost {
			posts = append(posts, call.Message)
		}
	}
	if len(posts) != 1 {
		t.Fatalf("owner received %d DMs, want one", len(posts))
	}
	for _, want := range []string{codex.Name, installed, verified, "confined launch refused"} {
		if !strings.Contains(posts[0].Text, want) {
			t.Errorf("owner DM %q lacks %q", posts[0].Text, want)
		}
	}
	// A new runner/notifier uses the same persisted episode and outbox key.
	stopNotices()
	r = newRunner()
	stopNotices = startVersionNotices(ctx, r, []*chat.FrontEnd{otherFront, fe}, 250*time.Millisecond)
	// Passing the version check closes the episode even if authentication,
	// the fixture's next prerequisite, refuses the launch. No host is run.
	writeVersion(verified)
	l.Session, l.Thread, l.Model = 4, 4, "gpt-6-luna"
	err = r.Start(ctx, l)
	var checked *agent.VersionVerifiedError
	if !errors.As(err, &checked) {
		t.Fatalf("expected a later prerequisite refusal after version verification: %v", err)
	}
	writeVersion(installed)
	l.Session, l.Thread = 5, 5
	refused(r.Start(ctx, l))
	eventually(t, "same-day recurring version refusal DM", 5*time.Second, func() bool {
		posts := 0
		for _, call := range driver.Calls(dm) {
			if call.Op == fakesurface.OpPost {
				posts++
			}
		}
		return posts == 2
	})
	var queued, closed int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_outbox`).Scan(&queued); err != nil || queued != 2 {
		t.Fatalf("queued %d notices for two incidents, want two: %v", queued, err)
	}
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*),sum(closed) FROM agent_version_outages`).Scan(&episodes, &closed); err != nil || episodes != 2 || closed != 1 {
		t.Fatalf("episodes %d, closed %d; want two incidents, first recovered: %v", episodes, closed, err)
	}
	if other == "no-owner-identity" {
		eventually(t, "unlisted owner identity does not leave notices pending", 5*time.Second, func() bool {
			var told int
			return st.DB.QueryRowContext(ctx, `SELECT sum(told) FROM agent_version_outages`).Scan(&told) == nil && told == 2
		})
	}
	var logins int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM login_outages`).Scan(&logins); err != nil || logins != 0 {
		t.Fatalf("version refusal opened %d login outages: %v", logins, err)
	}
}

type versionTimeoutDriver struct{ surface.Driver }

func (d versionTimeoutDriver) OpenDirect(ctx context.Context, _ string) (surface.Conversation, error) {
	<-ctx.Done()
	return surface.Conversation{}, ctx.Err()
}
