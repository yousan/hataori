package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/holder/tmux"
	"github.com/yousan/hataori/internal/host"
)

func TestCloseAsleepKeepsAttachedAndRecentlyDetachedTerminals(t *testing.T) {
	f := newFixture(t, options{terminal: true})
	f.start("reply ready")
	waitFor(t, "turn end", 15*time.Second, f.has("turn_ended", 1))
	dir := StateDir(f.root, 1)
	attachment, err := host.Attach(host.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Close()
	markAsleep := func() {
		t.Helper()
		old := time.Now().Add(-24 * time.Hour).UnixMilli()
		if _, err := f.st.DB.Exec(`UPDATE sessions SET state='asleep',updated_at=?; UPDATE threads SET state='asleep',updated_at=?`, old, old); err != nil {
			t.Fatal(err)
		}
	}
	markAsleep()
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
		t.Fatalf("attached: closed=%d, err=%v", n, err)
	}
	attachment.Close()
	client, err := host.DialContext(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitFor(t, "detach recorded", 5*time.Second, func() bool {
		n, detached, err := client.Attached(context.Background())
		return err == nil && n == 0 && !detached.IsZero()
	})
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
		t.Fatalf("recently detached: closed=%d, err=%v", n, err)
	}
	if got := sessionState(t, f.st, 1); got != "asleep" {
		t.Fatalf("state %s", got)
	}
}

func TestCloseAsleepKeepsBackgroundAndPreparedAttachment(t *testing.T) {
	for _, tc := range []struct{ name, sql string }{
		{"background", `UPDATE turns SET background=1`},
		{"prepared attachment", `UPDATE sessions SET attach_requested_at=updated_at`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, options{})
			f.start("reply ready")
			waitFor(t, "turn end", 15*time.Second, f.has("turn_ended", 1))
			old := time.Now().Add(-24 * time.Hour).UnixMilli()
			if _, err := f.st.DB.Exec(`UPDATE sessions SET state='asleep',updated_at=?; UPDATE threads SET state='asleep',updated_at=?`, old, old); err != nil {
				t.Fatal(err)
			}
			if tc.name == "prepared attachment" {
				if _, err := f.st.DB.Exec(`UPDATE sessions SET attach_requested_at=?`, time.Now().UnixMilli()); err != nil {
					t.Fatal(err)
				}
			} else if _, err := f.st.DB.Exec(tc.sql); err != nil {
				t.Fatal(err)
			}
			if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
				t.Fatalf("closed=%d, err=%v", n, err)
			}
		})
	}
}

func TestCloseAsleepAcceptsStaleBackgroundOnlyAfterHostEnds(t *testing.T) {
	f := newFixture(t, options{idlePeriod: 50 * time.Millisecond, completed: 50 * time.Millisecond})
	f.start("background 60s\nreply ready")
	// The agent's end is not the host's end: until the host has recorded its
	// own, the pass cannot tell stale background work from live work and
	// correctly refuses, so wait for both.
	waitFor(t, "sleep after background grace", 15*time.Second, func() bool {
		return sessionState(t, f.st, 1) == "asleep" && !agentAlive(t, f.root, 1) && hostEnded(f.root, 1)
	})
	var background int
	if err := f.st.DB.QueryRow(`SELECT background FROM turns ORDER BY id DESC LIMIT 1`).Scan(&background); err != nil || background == 0 {
		t.Fatalf("test needs a retained background count: %d %v", background, err)
	}
	old := time.Now().Add(-24 * time.Hour).UnixMilli()
	if _, err := f.st.DB.Exec(`UPDATE sessions SET updated_at=?; UPDATE threads SET updated_at=?`, old, old); err != nil {
		t.Fatal(err)
	}
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 1 {
		t.Fatalf("closed=%d, err=%v, log=%s", n, err, f.log.String())
	}
}

func TestCloseAsleepRefusesUnknownRemoteHost(t *testing.T) {
	f, _ := remoteFixture(t, true)
	seedRemote(t, f, 1, "reply remote")
	waitFor(t, "remote turn end", 15*time.Second, f.has("turn_ended", 1))
	f.run.Close()
	remote, err := f.run.remoteSession(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := remote.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	socket := host.SocketPath(metadata.StateDir)
	if err := os.Rename(socket, socket+".held"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(socket+".held", socket); err != nil {
			t.Error(err)
		}
	}()
	metadata, err = remote.Info(context.Background())
	if err != nil || metadata.State != "unknown" {
		t.Fatalf("fixture needs uncertain host identity: state=%s err=%v", metadata.State, err)
	}
	old := time.Now().Add(-24 * time.Hour).UnixMilli()
	if _, err := f.st.DB.Exec(`UPDATE sessions SET state='asleep',updated_at=?; UPDATE threads SET state='asleep',updated_at=?`, old, old); err != nil {
		t.Fatal(err)
	}
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
		t.Fatalf("unknown remote: closed=%d, err=%v", n, err)
	}
	if got := sessionState(t, f.st, 1); got != "asleep" {
		t.Fatalf("state %s", got)
	}
}

func TestCloseAsleepKeepsRecentRelayTerminal(t *testing.T) {
	f := newFixture(t, options{})
	f.start("reply ready")
	waitFor(t, "turn end", 15*time.Second, f.has("turn_ended", 1))
	dir := StateDir(f.root, 1)
	f.run.Close()
	if _, err := host.Stop(dir, time.Second, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, host.StatusFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Start(f.run.Host, dir, host.Spec{Relay: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Stop(dir, time.Second, time.Second); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if _, err := f.st.DB.Exec(`UPDATE sessions SET state='asleep',updated_at=?; UPDATE threads SET state='asleep',updated_at=?`, old.UnixMilli(), old.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
		t.Fatalf("recent relay end: closed=%d err=%v", n, err)
	}
	if err := os.Chtimes(filepath.Join(dir, host.StatusFile), old, old); err != nil {
		t.Fatal(err)
	}
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 1 {
		t.Fatalf("relay grace elapsed: closed=%d err=%v", n, err)
	}
}

func TestCloseAsleepWaitsForRelayStop(t *testing.T) {
	f := newFixture(t, options{})
	f.start("reply ready")
	waitFor(t, "turn end", 15*time.Second, f.has("turn_ended", 1))
	f.run.Close()
	old := time.Now().Add(-24 * time.Hour).UnixMilli()
	if _, err := f.st.DB.Exec(`UPDATE sessions SET state='asleep',updated_at=?; UPDATE threads SET state='asleep',updated_at=?`, old, old); err != nil {
		t.Fatal(err)
	}
	// A valid, unattached window is important: an invalid reference would
	// make the previous implementation refuse too, masking the regression.
	window, err := tmux.Window(filepath.Join(t.TempDir(), "socket")+",123,0", "%1", 456)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "attachment-probed")
	t.Setenv("HATAORI_TEST_ATTACH_PROBE", marker)
	stub := filepath.Join(t.TempDir(), "attachment-stub")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\n: > \"$HATAORI_TEST_ATTACH_PROBE\"\nprintf '0 hataori-format-complete=1\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	f.run.Tmux = &tmux.Holder{Tmux: stub}
	if attached, err := f.run.Tmux.Attached(context.Background(), window); err != nil || attached {
		t.Fatalf("stub must prove unattached: %v %v", attached, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(window)
	if err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(StateDir(f.root, 1), HeldFile)
	if err := os.WriteFile(note, data, 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(note)
	// No real tmux server is used. Its pending stop must block the age pass
	// even though the holder's attachment probe would answer zero.
	attached, _ := f.run.closeAttachments(context.Background(), &live{id: 1, dir: StateDir(f.root, 1)})
	if !attached {
		t.Fatal("pending relay stop did not preserve detach grace")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("pending stop probed attachment: %v", err)
	}
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
		t.Fatalf("relay stop pending: closed=%d err=%v", n, err)
	}
}
