package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// The native /agent command of #2401 delivered again after a daemon
// restart (#2770). TestAgentSwitchThroughTheDaemonKeepsTheThreadAndItsWork
// repeats the control operation; this drives the chat command itself, whose
// receipt and completion are a boundary of their own: a switch made before
// the restart whose transient response was never dismissed, and a refusal
// answered before it, are each delivered again with the same command id.

// finishSurface is the remote surface (remote_test.go) whose driver also
// dismisses a command's transient response (surface.CommandFinisher), as
// the Discord driver does. Each dismissal is recorded in the directory its
// settings name, under "finish-attempts" when it starts and "finished" when
// it is done. While the file "hold" is there, a dismissal waits: the daemon
// can be killed after a switch and before its command is complete.
const finishSurface = "remote-finish-surface"

func init() {
	if err := surface.Register(finishSurface, finishDriver); err != nil {
		panic(err)
	}
}

// finishingRemote is the remote driver with FinishCommand.
type finishingRemote struct {
	*remote
	dir string
}

var _ surface.CommandFinisher = (*finishingRemote)(nil)

func finishDriver(root *os.Root, settings []byte) (surface.Driver, error) {
	var s struct{ Finished string }
	if err := json.Unmarshal(settings, &s); err != nil || s.Finished == "" {
		return nil, errors.New("remote finish surface: no directory")
	}
	d, err := remoteDriver(root, settings)
	if err != nil {
		return nil, err
	}
	return &finishingRemote{remote: d.(*remote), dir: s.Finished}, nil
}

func (d *finishingRemote) FinishCommand(ctx context.Context, ref surface.MessageRef) error {
	if err := appendLine(filepath.Join(d.dir, "finish-attempts"), ref.ID); err != nil {
		return err
	}
	for {
		if _, err := os.Stat(filepath.Join(d.dir, "hold")); os.IsNotExist(err) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return appendLine(filepath.Join(d.dir, "finished"), ref.ID)
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readLines is the lines of the file at path; none when it is not there.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// commandReplayMutation breaks the replay on purpose, for the negative
// controls: each must make the check that guards against it fail.
type commandReplayMutation int

const (
	// replayAsIs delivers each command again as the service would.
	replayAsIs commandReplayMutation = iota
	// replayForgetRefusal drops the retained record that the invalid
	// command was answered, before it is delivered again.
	replayForgetRefusal
	// replayLoseIdentity delivers the switch again under a new command id.
	replayLoseIdentity
)

// The checks the negative controls aim at.
const (
	checkRefusalStands = "the redelivered refusal"
	checkSwitchOnce    = "the redelivered switch"
)

func TestAgentCommandReplayAfterRestartSwitchesOnce(t *testing.T) {
	t.Parallel()
	if problem := runAgentCommandReplay(t, replayAsIs); problem != "" {
		t.Fatal(problem)
	}
}

// TestAgentCommandReplayNegativeControls runs the same test with the
// replay broken, and checks that it fails where it should.
func TestAgentCommandReplayNegativeControls(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		mutate commandReplayMutation
		want   string
	}{
		{"refusal answer forgotten", replayForgetRefusal, checkRefusalStands},
		{"command identity lost", replayLoseIdentity, checkSwitchOnce},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			problem := runAgentCommandReplay(t, c.mutate)
			if !strings.HasPrefix(problem, c.want+":") {
				t.Fatalf("with the replay broken the test reported %q, want a failure of %q", problem, c.want)
			}
			t.Logf("failed as it should: %s", problem)
		})
	}
}

// runAgentCommandReplay drives /agent through a daemon and a restart, and
// returns the first check that failed, starting with its name, or "".
//
// A worker thread on the first fake adapter is asked for the second agent
// while the instance does not configure it: the command is refused. The
// daemon restarts with the second agent configured, and the refused
// command, delivered again, stays refused. A new command then switches the
// thread; the daemon is killed while the command's transient response is
// being dismissed, starts again, and the same command delivered again
// finishes without a second switch.
func runAgentCommandReplay(t *testing.T, mutate commandReplayMutation) string {
	t.Helper()
	first, second := newSwitchAgentFake(t), newSwitchAgentFake(t)
	finish := t.TempDir()
	p := newProcRoot(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"] = map[string]any{fake.Name: first.config()}
		cfg["drivers"] = map[string]any{finishSurface: map[string]any{"socket": "SOCKET", "finished": finish}}
		cfg["scopes"].([]map[string]any)[0]["client"] = finishSurface
	})
	limits := fakesurface.DefaultLimits
	limits.Commands = true
	p.driver.SetLimits(limits)
	p.start(t)
	p.in(c1, "!go repo:"+bareRepo(t)+" reply on the first agent")
	th := p.thread(t, 0)
	p.posted(t, th, "on the first agent")

	var thread int64
	var ws string
	if err := p.db(t).QueryRow(`SELECT id, workspace FROM threads`).Scan(&thread, &ws); err != nil || ws == "" {
		t.Fatalf("thread %d workspace %q: %v", thread, ws, err)
	}
	// idle waits until the thread's newest session is idle with nothing in
	// flight, and returns it.
	idle := func() int64 {
		t.Helper()
		var sid int64
		eventually(t, "the thread to be idle", 15*time.Second, func() bool {
			var state string
			var busy int
			if p.db(t).QueryRow(`SELECT s.id, s.state,
				(SELECT count(*) FROM turns WHERE session_id = s.id AND ended_at IS NULL) +
				(SELECT count(*) FROM pending_inputs WHERE session_id = s.id)
				FROM sessions s WHERE s.thread_id = ? ORDER BY s.id DESC LIMIT 1`, thread).Scan(&sid, &state, &busy) != nil {
				return false
			}
			return control.State(state) == control.Idle && busy == 0
		})
		return sid
	}
	sessions := func() int {
		t.Helper()
		var n int
		if err := p.db(t).QueryRow(`SELECT count(*) FROM sessions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	firstSession := idle()

	// The work no command may touch: a commit that was never pushed, an
	// untracked file, and the thread's chat links.
	switchGit(t, ws, "checkout", "-q", "-b", switchBranch)
	if err := os.WriteFile(filepath.Join(ws, "committed.txt"), []byte("committed, not pushed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	switchGit(t, ws, "add", "committed.txt")
	switchGit(t, ws, "commit", "-q", "-m", "work not pushed")
	if err := os.WriteFile(filepath.Join(ws, "untracked-sentinel"), []byte("untracked \x00 bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if remote := switchGit(t, ws, "branch", "-r", "--contains", "HEAD"); strings.TrimSpace(remote) != "" {
		t.Fatalf("the fixture commit is on %q already", remote)
	}
	work := func() string {
		t.Helper()
		var b strings.Builder
		b.WriteString(switchGit(t, ws, "for-each-ref", "--format=%(refname) %(objectname)"))
		b.WriteString(switchGit(t, ws, "symbolic-ref", "HEAD"))
		b.WriteString(switchGit(t, ws, "status", "--porcelain=v1", "--untracked-files=all", "--ignored"))
		for _, f := range []string{"committed.txt", "untracked-sentinel"} {
			c, err := os.ReadFile(filepath.Join(ws, f))
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(f + ": " + strconv.Quote(string(c)) + "\n")
		}
		_, out, _ := cli(t, "threads", "--root", p.root)
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			var x struct {
				Thread int64
				Links  json.RawMessage
			}
			if json.Unmarshal([]byte(l), &x) == nil && x.Thread == thread {
				b.WriteString("links: " + string(x.Links) + "\n")
			}
		}
		return b.String()
	}
	before := work()
	if !strings.Contains(before, "links: [") || !strings.Contains(before, th.Thread) {
		t.Fatalf("the thread's links are not in the fixture:\n%s", before)
	}
	unchanged := func(when string) {
		t.Helper()
		if after := work(); after != before {
			t.Fatalf("%s changed the work:\nbefore:\n%s\nafter:\n%s", when, before, after)
		}
	}

	owner := fakesurface.Person(e2eOwner)
	toSecond := surface.Arg{Name: "agent", Value: secondAgent}
	// answers are the posts in the thread that answer command id in place.
	answers := func(id string) int {
		n := 0
		for _, c := range p.driver.Calls(th) {
			if c.Op == fakesurface.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == id {
				n++
			}
		}
		return n
	}
	// handled returns once every command delivered before it was handled:
	// the service delivers in order and the front end handles one command
	// at a time, so an answer to a later /agent with no options shows it.
	handled := func() {
		t.Helper()
		probe := p.driver.InjectCommand(th, owner, "agent")
		eventually(t, "the answer to the status probe", 15*time.Second, func() bool { return answers(probe.ID) == 1 })
	}

	// 1. The second agent is not configured: the command is refused in
	// place, and nothing is switched.
	invalid := p.driver.InjectCommand(th, owner, "agent", toSecond)
	eventually(t, "the refusal", 15*time.Second, func() bool { return answers(invalid.ID) == 1 })
	if n := sessions(); n != 1 || len(second.starts(t)) != 0 {
		t.Fatalf("the refused command made %d sessions and %d starts of the second agent", n, len(second.starts(t)))
	}
	unchanged("the refused command")

	// 2. The daemon restarts with the second agent configured. The refused
	// command delivered again is still refused: no replacement, no
	// handoff, and no second answer.
	p.kill(t)
	cfgPath := filepath.Join(p.root, instance.ConfigFile)
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["adapters"].(map[string]any)[secondAgent] = second.config()
	if b, err = json.Marshal(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if mutate == replayForgetRefusal {
		db, err := sql.Open("sqlite", "file:"+filepath.Join(p.root, store.File))
		if err != nil {
			t.Fatal(err)
		}
		res, err := db.Exec(`DELETE FROM chat_notices WHERE message = ?`, "agent-answered:"+invalid.ID)
		db.Close()
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("forgetting the answer: %d rows", n)
		}
	}
	p.start(t)
	if got := idle(); got != firstSession {
		t.Fatalf("after the restart the thread's session is %d, was %d", got, firstSession)
	}
	p.svc.Command(invalid)
	handled()
	time.Sleep(500 * time.Millisecond) // for a start or input that should not come
	if n, starts, h := sessions(), len(second.starts(t)), second.handoffs(t); n != 1 || starts != 0 || h != 0 {
		return checkRefusalStands + ": it switched the thread: " + strconv.Itoa(n) + " sessions, " +
			strconv.Itoa(starts) + " starts and " + strconv.Itoa(h) + " handoffs of the second agent"
	}
	if n := answers(invalid.ID); n != 1 {
		return checkRefusalStands + ": answered " + strconv.Itoa(n) + " times"
	}
	if got := idle(); got != firstSession {
		return checkRefusalStands + ": the thread's session is " + strconv.FormatInt(got, 10)
	}
	unchanged("the redelivered refusal")

	// 3. A distinct command switches the thread: one replacement on the
	// second agent, in the same workspace, whose one input is the handoff.
	// Its transient response is held, so the command does not complete.
	if err := os.WriteFile(filepath.Join(finish, "hold"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	valid := p.driver.InjectCommand(th, owner, "agent", toSecond)
	var start switchStart
	eventually(t, "the replacement's handoff", 15*time.Second, func() bool {
		ss := second.starts(t)
		if len(ss) != 1 {
			return false
		}
		start = ss[0]
		return len(second.inputs(t, start.pid)) > 0
	})
	secondSession := idle()
	eventually(t, "the dismissal of the command's response", 15*time.Second, func() bool {
		return slices.Contains(readLines(t, filepath.Join(finish, "finish-attempts")), valid.ID)
	})
	if secondSession == firstSession || sessions() != 2 {
		t.Fatalf("the switch: session %d, %d sessions", secondSession, sessions())
	}
	var agentName string
	if err := p.db(t).QueryRow(`SELECT agent FROM sessions WHERE id = ? AND thread_id = ?`, secondSession, thread).Scan(&agentName); err != nil || agentName != secondAgent {
		t.Fatalf("the thread's session %d runs %q: %v", secondSession, agentName, err)
	}
	if d, w := switchReal(t, start.dir), switchReal(t, ws); d != w {
		t.Fatalf("the replacement runs in %q, the workspace is %q", start.dir, ws)
	}
	if ins := second.inputs(t, start.pid); len(ins) != 1 || !strings.HasPrefix(ins[0], switchHandoffStart) {
		t.Fatalf("the replacement's inputs %q, want the one handoff", ins)
	}
	if first.handoffs(t) != 0 || second.handoffs(t) != 1 {
		t.Fatalf("handoffs: first agent %d, second %d", first.handoffs(t), second.handoffs(t))
	}
	if n := answers(valid.ID); n != 0 {
		t.Fatalf("the switch was answered %d times; its only notice is the thread's switched-agent line", n)
	}
	unchanged("the switch")

	// 4. The daemon is killed before the command completed, and starts
	// again. The same command delivered again completes it, and switches
	// nothing.
	p.kill(t)
	if got := readLines(t, filepath.Join(finish, "finished")); len(got) != 0 {
		t.Fatalf("the command completed before the restart: %q", got)
	}
	if err := os.Remove(filepath.Join(finish, "hold")); err != nil {
		t.Fatal(err)
	}
	p.start(t)
	if got := idle(); got != secondSession {
		t.Fatalf("after the restart the thread's session is %d, was %d", got, secondSession)
	}
	again := valid
	if mutate == replayLoseIdentity {
		again.ID += "-again"
		again.Reply = &surface.MessageRef{Conv: th, ID: again.ID}
	}
	p.svc.Command(again)
	handled()
	time.Sleep(500 * time.Millisecond) // for a start or input that should not come
	if got := readLines(t, filepath.Join(finish, "finished")); !slices.Equal(got, []string{valid.ID}) {
		return checkSwitchOnce + ": the completed commands are " + strconv.Quote(strings.Join(got, " ")) +
			", want only " + strconv.Quote(valid.ID)
	}
	if n, starts, h := sessions(), len(second.starts(t)), second.handoffs(t); n != 2 || starts != 1 || h != 1 || first.handoffs(t) != 0 {
		return checkSwitchOnce + ": it switched again: " + strconv.Itoa(n) + " sessions, " +
			strconv.Itoa(starts) + " starts and " + strconv.Itoa(h) + " handoffs of the second agent"
	}
	if got := idle(); got != secondSession {
		return checkSwitchOnce + ": the thread's session is " + strconv.FormatInt(got, 10) + ", was " + strconv.FormatInt(secondSession, 10)
	}
	if n := answers(again.ID); n != 0 {
		return checkSwitchOnce + ": answered " + strconv.Itoa(n) + " times"
	}
	if ins := second.inputs(t, start.pid); len(ins) != 1 {
		return checkSwitchOnce + ": the retained agent took " + strconv.Quote(strings.Join(ins, " | "))
	}
	unchanged("the redelivered switch")
	return ""
}
