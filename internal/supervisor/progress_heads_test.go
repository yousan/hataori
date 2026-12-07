package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/workspace"
)

// headGit runs git in dir for a fixture, with no configuration but its own.
func headGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := osexec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// headRepo makes a repository with one commit at dir and returns its HEAD.
func headRepo(t *testing.T, dir, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	headGit(t, dir, "init", "-q")
	return headCommit(t, dir, "a.txt", content)
}

func headCommit(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	headGit(t, dir, "add", name)
	headGit(t, dir, "commit", "-q", "-m", content)
	return headGit(t, dir, "rev-parse", "HEAD")
}

// headFixture is a scope c1 with a supervisor thread 1 and a worker thread 2
// whose workspace is dir, on machine.
func headFixture(t *testing.T, dir, machine string) *core.Core {
	t.Helper()
	c := remindStore(t)
	if machine != store.LocalMachine {
		if _, err := c.Store.DB.Exec(`INSERT INTO machines(key, ssh, root, configured) VALUES (?, 'fixture', 'fixture', 1)`, machine); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Store.DB.Exec(`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, created_at, updated_at, workspace, machine)
		VALUES (1, 'c1', 'sv', 'p', 'idle', 1, 'supervisor', 0, 0, '', 'local'), (2, 'c1', 'w', 'p', 'idle', 0, 'ordinary', 0, 0, ?, ?)`, dir, machine); err != nil {
		t.Fatal(err)
	}
	return c
}

// headEvent appends an event of thread to the log and returns it as read.
func headEvent(t *testing.T, c *core.Core, thread control.ThreadID, kind control.EventKind, data map[string]any) control.Event {
	t.Helper()
	b, _ := json.Marshal(data)
	e := control.Event{Thread: thread, Kind: kind, Data: b}
	err := c.Store.Update(context.Background(), func(tx *store.Tx) error {
		pos, err := tx.Append(context.Background(), e)
		e.Pos = pos
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Scope = "c1"
	return e
}

func startedData(session, turn int64, from string) map[string]any {
	d := map[string]any{"by": "caller", "session": session, "turn": turn, "key": "k"}
	if from != "" {
		d["from"] = from
	}
	return d
}

func endedData(session, turn int64, from string) map[string]any {
	d := map[string]any{"by": "caller", "session": session, "turn": turn, "outcome": "completion", "background": 0}
	if from != "" {
		d["from"] = from
	}
	return d
}

// handled hands e to o and fails the test on an error.
func handled(t *testing.T, o *HeadObserver, e control.Event) {
	t.Helper()
	if err := o.handle(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

// heads returns the retained observations of thread 2's turn.
func heads(t *testing.T, c *core.Core, session, turn int64) (loopProgressObservation, loopProgressObservation) {
	t.Helper()
	before, after, err := turnHeads(context.Background(), c.Store.DB, "c1", 2, session, turn)
	if err != nil {
		t.Fatal(err)
	}
	return before, after
}

// progressed says whether the reducer takes thread 2's cycle of the turn,
// with the retained observations, as progress: a first cycle with no
// progress leaves a count of one.
func progressed(t *testing.T, c *core.Core, session, turn int64) bool {
	t.Helper()
	before, after := heads(t, c, session, turn)
	s, err := reduceLoopProgress(loopProgressState{Scope: "c1"}, loopProgressFact{Position: 1, Kind: loopProgressCycle, Wake: 1,
		Scope: "c1", Worker: 2, Session: session, Turn: turn, Before: before, After: after})
	if err != nil {
		t.Fatal(err)
	}
	return s.Counts[loopProgressKey{Worker: 2}] == 0
}

func storedReason(t *testing.T, c *core.Core, session, turn int64, side string) string {
	t.Helper()
	var r string
	if err := c.Store.DB.QueryRow(`SELECT reason FROM turn_heads WHERE session_id = ? AND turn = ? AND side = ?`, session, turn, side).Scan(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

// A turn the supervisor started keeps the HEAD before and after it, bound to
// its scope, thread, session, turn and workspace: one that made a commit is
// progress, one that did not is not. A turn the supervisor did not start is
// not observed.
func TestTurnHeadsPairTheSameTurn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "w")
	first := headRepo(t, dir, "one")
	c := headFixture(t, dir, store.LocalMachine)
	o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log}

	handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1"))))
	second := headCommit(t, dir, "b.txt", "two")
	handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 1, ID("c1"))))
	before, after := heads(t, c, 7, 1)
	if before.State != loopProgressHeadKnown || before.Head != first || after.State != loopProgressHeadKnown || after.Head != second {
		t.Fatalf("before %+v, after %+v; want %s then %s", before, after, first, second)
	}
	if before.Scope != "c1" || before.Worker != 2 || before.Session != 7 || before.Turn != 1 ||
		before.Workspace == "" || before.Workspace != after.Workspace {
		t.Fatalf("identity: before %+v, after %+v", before, after)
	}
	if !progressed(t, c, 7, 1) {
		t.Error("a turn that made a commit is no progress")
	}

	handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 2, ID("c1"))))
	handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 2, ID("c1"))))
	if before, after := heads(t, c, 7, 2); before.Head != second || after.Head != second {
		t.Fatalf("same HEAD: before %+v, after %+v", before, after)
	}
	if progressed(t, c, 7, 2) {
		t.Error("a turn with the same HEAD is progress")
	}

	// A person's turn, and another scope's supervisor's, are not observed;
	// the start of one turn is not taken as the start of the next.
	handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 3, "")))
	headCommit(t, dir, "c.txt", "three")
	handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 3, "")))
	handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 4, ID("c2"))))
	var n int
	if err := c.Store.DB.QueryRow(`SELECT count(*) FROM turn_heads WHERE turn IN (3, 4)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d observations of turns the supervisor did not start, %v", n, err)
	}
	if progressed(t, c, 7, 3) {
		t.Error("a turn never observed is progress")
	}
	// The end of turn 2 read for turn 1's start: another turn, refused.
	b1, _ := heads(t, c, 7, 1)
	_, a2 := heads(t, c, 7, 2)
	s, err := reduceLoopProgress(loopProgressState{Scope: "c1"}, loopProgressFact{Position: 1, Kind: loopProgressCycle, Wake: 1,
		Scope: "c1", Worker: 2, Session: 7, Turn: 1, Before: b1, After: a2})
	if err != nil || s.Counts[loopProgressKey{Worker: 2}] != 1 {
		t.Errorf("observations of two turns compared: %v, %v", s.Counts, err)
	}
	// Retained observations are read only for the thread asked for.
	if before, after, err := turnHeads(context.Background(), c.Store.DB, "c1", 3, 7, 1); err != nil ||
		before.State != loopProgressHeadUnknown || after.State != loopProgressHeadUnknown {
		t.Errorf("another thread's observations: %+v, %+v, %v", before, after, err)
	}
	if before, _, err := turnHeads(context.Background(), c.Store.DB, "c2", 2, 7, 1); err != nil || before.State != loopProgressHeadUnknown {
		t.Errorf("another scope's observations: %+v, %v", before, err)
	}
}

// snapshot is every file under dir, the repository's own included: its
// mode, and its content or link target.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		v := fi.Mode().String()
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			v += " -> " + l
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			v += " " + string(sha256.New().Sum(b))
		}
		out[p] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Observing changes nothing in the workspace: its untracked and ignored
// files, its unpushed commit, its stash, its index and its refs are the
// same, byte for byte.
func TestTurnHeadsAreReadOnly(t *testing.T) {
	root := t.TempDir()
	upstream := filepath.Join(root, "upstream")
	headRepo(t, upstream, "one")
	dir := filepath.Join(root, "w")
	headGit(t, root, "clone", "-q", upstream, dir)
	headCommit(t, dir, "unpushed.txt", "not pushed")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("stashed"), 0o644); err != nil {
		t.Fatal(err)
	}
	headGit(t, dir, "stash", "-q")
	for name, content := range map[string]string{"untracked.txt": "only copy", ".gitignore": "ignored.txt\n", "ignored.txt": "ignored", "a.txt": "changed, not staged"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := snapshot(t, dir)

	c := headFixture(t, dir, store.LocalMachine)
	o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log}
	handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1"))))
	handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 1, ID("c1"))))
	if before, after := heads(t, c, 7, 1); before.State != loopProgressHeadKnown || after.State != loopProgressHeadKnown {
		t.Fatalf("before %+v, after %+v", before, after)
	}
	got := snapshot(t, dir)
	for p, v := range want {
		if got[p] != v {
			t.Errorf("%s changed", p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s was made", p)
		}
	}
}

// What cannot be read on this machine, now, is not known, and never progress:
// a workspace on another machine, which is not opened here; none yet; no
// repository; a read that fails; and one that is interrupted. The work turn
// is not touched: the observer only stores.
func TestTurnHeadsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name, machine, state string
		dir                  func(t *testing.T) string
		cancel               bool
	}{
		{name: "other machine", machine: "worker", state: "unknown", dir: func(t *testing.T) string {
			dir := filepath.Join(t.TempDir(), "w")
			headRepo(t, dir, "local copy at the same path")
			return dir
		}},
		{name: "no workspace", machine: store.LocalMachine, state: "unknown", dir: func(*testing.T) string { return "" }},
		{name: "no repository", machine: store.LocalMachine, state: "missing", dir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") }},
		{name: "failed read", machine: store.LocalMachine, state: "failed", dir: func(t *testing.T) string {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: nowhere\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{name: "interrupted", machine: store.LocalMachine, state: "failed", cancel: true, dir: func(t *testing.T) string {
			dir := filepath.Join(t.TempDir(), "w")
			headRepo(t, dir, "one")
			return dir
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.dir(t)
			c := headFixture(t, dir, tc.machine)
			o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log}
			if tc.machine != store.LocalMachine {
				o.observe = func(context.Context, string) workspace.TurnHead {
					t.Fatal("a workspace of another machine was read here")
					return workspace.TurnHead{}
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel { // the daemon stops during the read
				o.observe = func(ctx context.Context, dir string) workspace.TurnHead {
					cancel()
					return workspace.ObserveTurnHead(ctx, dir)
				}
			}
			if err := o.handle(ctx, headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1")))); err != nil {
				t.Fatal(err)
			}
			handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 1, ID("c1"))))
			before, _ := heads(t, c, 7, 1)
			if string(before.State) != tc.state || before.Head != "" {
				t.Fatalf("observed %+v, want %s (%s)", before, tc.state, storedReason(t, c, 7, 1, headBefore))
			}
			if tc.cancel && storedReason(t, c, 7, 1, headBefore) != "interrupted" {
				t.Errorf("reason %q", storedReason(t, c, 7, 1, headBefore))
			}
			if progressed(t, c, 7, 1) {
				t.Error("an unknown observation is progress")
			}
		})
	}
}

// A read that may not be in its place is unknown: a start read after its
// turn ended, an end read after the thread's next turn started. A workspace
// reopened, or replaced at the same path, between the start and the end is
// another workspace, and its HEAD is not compared.
func TestTurnHeadsLateOrReplaced(t *testing.T) {
	t.Run("late", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "w")
		headRepo(t, dir, "one")
		c := headFixture(t, dir, store.LocalMachine)
		o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log}
		start := headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1")))
		headCommit(t, dir, "b.txt", "two")
		end := headEvent(t, c, 2, TurnEnded, endedData(7, 1, ID("c1")))
		headEvent(t, c, 2, "turn_started", startedData(7, 2, ""))
		headCommit(t, dir, "c.txt", "a person's")
		handled(t, o, start)
		handled(t, o, end)
		before, after := heads(t, c, 7, 1)
		if before.State != loopProgressHeadUnknown || after.State != loopProgressHeadUnknown {
			t.Fatalf("late reads: before %+v, after %+v", before, after)
		}
		if r := storedReason(t, c, 7, 1, headAfter); r != headLate {
			t.Errorf("reason %q", r)
		}
		if progressed(t, c, 7, 1) {
			t.Error("a late read is progress")
		}
	})
	t.Run("reopened", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "w")
		headRepo(t, dir, "one")
		c := headFixture(t, dir, store.LocalMachine)
		o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log}
		handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1"))))
		headEvent(t, c, 2, "reopened", map[string]any{"session": 7, "workspace": "remade", "conversation": "new"})
		headCommit(t, dir, "b.txt", "two")
		handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 1, ID("c1"))))
		before, after := heads(t, c, 7, 1)
		if before.State != loopProgressHeadKnown || after.State != loopProgressHeadKnown || before.Workspace == after.Workspace {
			t.Fatalf("before %+v, after %+v", before, after)
		}
		if progressed(t, c, 7, 1) {
			t.Error("a reopened workspace's HEAD was compared with the one before")
		}
	})
	t.Run("replaced at the same path", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "w")
		headRepo(t, dir, "one")
		c := headFixture(t, dir, store.LocalMachine)
		o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log}
		handled(t, o, headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1"))))
		if err := os.Rename(dir, dir+".old"); err != nil {
			t.Fatal(err)
		}
		headRepo(t, dir, "another")
		handled(t, o, headEvent(t, c, 2, TurnEnded, endedData(7, 1, ID("c1"))))
		before, after := heads(t, c, 7, 1)
		if before.State != loopProgressHeadKnown || after.State != loopProgressHeadKnown || before.Head == after.Head || before.Workspace == after.Workspace {
			t.Fatalf("before %+v, after %+v", before, after)
		}
		if progressed(t, c, 7, 1) {
			t.Error("a replaced workspace's HEAD was compared with the one before")
		}
	})
}

// After a restart the observer reads on from its last stored observation:
// what it stored is kept, not read again, and what came while it was down
// is read once. A first run starts at the end of the log.
func TestHeadObserverRestart(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "w")
	first := headRepo(t, dir, "one")
	c := headFixture(t, dir, store.LocalMachine)
	reads := 0
	o := &HeadObserver{Core: c, Scope: "c1", Log: c.Log, observe: func(ctx context.Context, dir string) workspace.TurnHead {
		reads++
		return workspace.ObserveTurnHead(ctx, dir)
	}}
	old := headEvent(t, c, 2, "turn_started", startedData(7, 1, ID("c1")))
	if from, err := o.start(ctx); err != nil || from != old.Pos {
		t.Fatalf("a first run starts after %d, %v; want the end of the log, %d", from, err, old.Pos)
	}

	// What a run before the restart stored.
	start := headEvent(t, c, 2, "turn_started", startedData(7, 2, ID("c1")))
	handled(t, o, start)
	second := headCommit(t, dir, "b.txt", "two")
	headEvent(t, c, 2, TurnEnded, endedData(7, 2, ID("c1"))) // while it is down
	if from, err := o.start(ctx); err != nil || from != start.Pos {
		t.Fatalf("a run starts after %d, %v; want %d", from, err, start.Pos)
	}
	count := func() int {
		var n int
		if err := c.Store.DB.QueryRow(`SELECT count(*) FROM turn_heads`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); o.Run(runCtx) }()
	for deadline := time.Now().Add(10 * time.Second); count() < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			break
		}
	}
	cancel()
	<-done
	before, after := heads(t, c, 7, 2)
	if before.Head != first || after.Head != second || reads != 2 {
		t.Fatalf("before %+v, after %+v, %d reads", before, after, reads)
	}
	if b, _ := heads(t, c, 7, 1); b.State != loopProgressHeadUnknown {
		t.Errorf("a turn started before the first run: %+v", b)
	}

	// The stored ones handed again are neither read nor changed.
	headCommit(t, dir, "c.txt", "three")
	handled(t, o, start)
	handled(t, o, control.Event{Pos: start.Pos + 1, Thread: 2, Scope: "c1", Kind: TurnEnded, Data: mustJSON(endedData(7, 2, ID("c1")))})
	if reads != 2 {
		t.Errorf("stored observations were read again: %d reads", reads)
	}
	if b, a := heads(t, c, 7, 2); b != before || a != after {
		t.Errorf("stored observations changed: %+v, %+v", b, a)
	}
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
