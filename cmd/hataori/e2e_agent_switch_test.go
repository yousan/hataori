package main

import (
	"bufio"
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/wire"
)

// The idle agent switch of #2146 through a real daemon (#2399): a worker
// thread on one fake adapter switches to another over the control
// connection and back, and keeps its thread, workspace and work, while
// each replacement starts a new native conversation whose one first input
// is the pointer handoff.

// switchHandoffStart and switchHistoryRead are parts of the handoff text
// (internal/handoff) the replacement agent must get: its opening, and the
// statement that the agent reads the thread's history on demand.
const (
	switchHandoffStart = "[This thread continues here on another agent."
	switchHistoryRead  = "The thread's full history is kept by hataori: read it yourself when you need details"
	switchBranch       = "switch-fixture"
)

// switchAgentFake is what one fake adapter of the test recorded: each
// program start's arguments and each input it took, by the program's pid.
type switchAgentFake struct {
	record, conversations string
}

// newSwitchAgentFake gives an adapter directories that end with the test.
func newSwitchAgentFake(t *testing.T) switchAgentFake {
	t.Helper()
	return switchAgentFake{record: t.TempDir(), conversations: t.TempDir()}
}

// config is the adapter's config section: the fake program, recording
// into the adapter's directories.
func (f switchAgentFake) config() fake.Config {
	return fake.Config{Command: []string{os.Args[0], "fake"}, Env: []string{"PATH=" + os.Getenv("PATH")},
		Record: f.record, Conversations: f.conversations}
}

// switchStart is one start of a fake program.
type switchStart struct {
	pid  int
	args []string
	dir  string
}

// starts are the program's starts so far, in pid order.
func (f switchAgentFake) starts(t *testing.T) []switchStart {
	t.Helper()
	names, _ := filepath.Glob(filepath.Join(f.record, "start-*.json"))
	var out []switchStart
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		var s struct {
			Args []string
			Dir  string
		}
		if err := json.Unmarshal(b, &s); err != nil {
			continue // being written
		}
		pid, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(n), "start-"), ".json"))
		out = append(out, switchStart{pid: pid, args: s.Args, dir: s.Dir})
	}
	slices.SortFunc(out, func(a, b switchStart) int { return a.pid - b.pid })
	return out
}

// inputs are the texts the program with pid took, in order.
func (f switchAgentFake) inputs(t *testing.T, pid int) []string {
	t.Helper()
	file, err := os.Open(filepath.Join(f.record, "inputs-"+strconv.Itoa(pid)+".jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var out []string
	sc := bufio.NewScanner(file)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var in struct{ Text string }
		if json.Unmarshal(sc.Bytes(), &in) == nil {
			out = append(out, in.Text)
		}
	}
	return out
}

// handoffs counts, over every start of the program, the inputs that are a
// pointer handoff.
func (f switchAgentFake) handoffs(t *testing.T) int {
	t.Helper()
	n := 0
	for _, s := range f.starts(t) {
		for _, in := range f.inputs(t, s.pid) {
			if strings.Contains(in, switchHandoffStart) {
				n++
			}
		}
	}
	return n
}

// switchFlag returns the value of flag name in args, if it is there.
func switchFlag(args []string, name string) (string, bool) {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// switchReal is dir with its links resolved.
func switchReal(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// switchGit runs git in dir, as a person committing work there would.
func switchGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	home := t.TempDir()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestAgentSwitchThroughTheDaemonKeepsTheThreadAndItsWork(t *testing.T) {
	t.Parallel()
	first, second := newSwitchAgentFake(t), newSwitchAgentFake(t)
	p := newProcRoot(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"] = map[string]any{fake.Name: first.config(), secondAgent: second.config()}
	})
	p.start(t)
	p.in(c1, "!go repo:"+bareRepo(t)+" reply on the first agent")
	th := p.thread(t, 0)
	p.posted(t, th, "on the first agent")

	var thread int64
	var ws string
	if err := p.db(t).QueryRow(`SELECT id, workspace FROM threads`).Scan(&thread, &ws); err != nil || ws == "" {
		t.Fatalf("thread %d workspace %q: %v", thread, ws, err)
	}
	// idle waits until the thread's newest session is idle with nothing
	// in flight, as a switch needs; it returns that session.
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
	firstSession := idle()

	// The work a switch must not touch: a branch with a commit that was
	// never pushed, an untracked file, and the thread's chat links.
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

	client, err := wire.Dial(p.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { client.Close() }()
	ctx := context.Background()

	// switchTo switches the idle thread to agent with key, and checks that
	// the agent's adapter started one new program, in the workspace, in a
	// new native conversation, whose one input is the thread's handoff,
	// with the workspace's branch and head commit (#2932).
	switchTo := func(f switchAgentFake, agentName, key string) (int64, switchStart) {
		t.Helper()
		head := strings.TrimSpace(switchGit(t, ws, "rev-parse", "HEAD"))
		want, err := handoff.Compose(ctx, p.db(t), control.ThreadID(thread), handoff.Facts{Branch: switchBranch, Head: head})
		if err != nil {
			t.Fatal(err)
		}
		started := len(f.starts(t))
		sid, err := client.SwitchAgent(ctx, control.SwitchAgentRequest{ID: control.ThreadID(thread), Key: key, Agent: agentName})
		if err != nil {
			t.Fatalf("switch to %s: %v", agentName, err)
		}
		var s switchStart
		eventually(t, "the replacement's handoff", 15*time.Second, func() bool {
			ss := f.starts(t)
			if len(ss) != started+1 {
				return false
			}
			s = ss[len(ss)-1]
			return len(f.inputs(t, s.pid)) > 0
		})
		if got := idle(); got != sid {
			t.Fatalf("the thread's newest session is %d, the switch returned %d", got, sid)
		}
		// The same directory, also where the temporary directory is a link
		// (macOS).
		if d, w := switchReal(t, s.dir), switchReal(t, ws); d != w {
			t.Fatalf("the replacement runs in %q, the workspace is %q", s.dir, ws)
		}
		// A new native conversation: no provider transcript of an earlier
		// session is resumed or read.
		if r, ok := switchFlag(s.args, "--resume"); ok {
			t.Fatalf("the replacement resumed the conversation %q: %v", r, s.args)
		}
		if _, ok := switchFlag(s.args, "--session"); !ok {
			t.Fatalf("the replacement started no new conversation: %v", s.args)
		}
		ins := f.inputs(t, s.pid)
		if len(ins) != 1 || ins[0] != want {
			t.Fatalf("the replacement's inputs %q, want the one handoff %q", ins, want)
		}
		for _, part := range []string{switchHandoffStart, switchHistoryRead, "Branch: " + switchBranch, "Head commit: " + head} {
			if !strings.Contains(ins[0], part) {
				t.Fatalf("the handoff has no %q:\n%s", part, ins[0])
			}
		}
		if after := work(); after != before {
			t.Fatalf("the switch to %s changed the work:\nbefore:\n%s\nafter:\n%s", agentName, before, after)
		}
		return sid, s
	}
	// turn sends script to the thread and waits for its answer.
	turn := func(script, answer string) {
		t.Helper()
		p.in(th, script)
		p.posted(t, th, answer)
		idle()
	}

	// The first program's conversation file, which the switch must leave
	// as it was: no one opens it for the new agent.
	conv := func(f switchAgentFake) map[string]string {
		t.Helper()
		out := map[string]string{}
		entries, _ := os.ReadDir(f.conversations)
		for _, e := range entries {
			b, err := os.ReadFile(filepath.Join(f.conversations, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = string(b)
		}
		return out
	}
	firstConv := conv(first)
	if len(firstConv) != 1 {
		t.Fatalf("the first agent's conversations: %v", firstConv)
	}

	secondSession, secondStart := switchTo(second, secondAgent, "switch-to-second")
	if got := conv(first); !maps.Equal(got, firstConv) {
		t.Fatalf("the first agent's conversation changed: %v, was %v", got, firstConv)
	}
	turn("recall", "recall: "+switchHandoffStart+" The earlier conversation is not there; what hataori recorded about the thread follows.]")
	if ins := second.inputs(t, secondStart.pid); len(ins) != 2 || ins[1] != "recall" {
		t.Fatalf("the second agent's inputs: %q", ins)
	}

	backSession, backStart := switchTo(first, fake.Name, "switch-back")
	if ss := first.starts(t); len(ss) != 2 || ss[0].pid == backStart.pid {
		t.Fatalf("the first agent's starts: %+v", ss)
	}
	if first.handoffs(t) != 1 || second.handoffs(t) != 1 {
		t.Fatalf("handoffs: first agent %d, second %d; want 1 each", first.handoffs(t), second.handoffs(t))
	}

	// A restart of the daemon, then the same request again: it is the
	// switch made before, and nothing starts again.
	p.restart(t)
	client.Close()
	if client, err = wire.Dial(p.root); err != nil {
		t.Fatal(err)
	}
	again, err := client.SwitchAgent(ctx, control.SwitchAgentRequest{ID: control.ThreadID(thread), Key: "switch-back", Agent: fake.Name})
	if err != nil || again != backSession {
		t.Fatalf("the repeated switch: session %d, %v; want %d", again, err, backSession)
	}
	time.Sleep(500 * time.Millisecond) // for a start or input that should not come
	if len(first.starts(t)) != 2 || len(second.starts(t)) != 1 || first.handoffs(t) != 1 || second.handoffs(t) != 1 {
		t.Fatalf("after the repeat: first agent %d starts %d handoffs, second %d starts %d handoffs",
			len(first.starts(t)), first.handoffs(t), len(second.starts(t)), second.handoffs(t))
	}
	turn("reply after the restart", "after the restart")
	if ins := first.inputs(t, backStart.pid); len(ins) != 2 || ins[1] != "reply after the restart" {
		t.Fatalf("the retained agent's inputs: %q", ins)
	}
	if after := work(); after != before {
		t.Fatalf("the restart changed the work:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// One thread and one workspace; three sessions, each in its own native
	// conversation; and each turn kept with the agent that ran it.
	db := p.db(t)
	var threads int
	var workspace string
	if err := db.QueryRow(`SELECT count(*), max(workspace) FROM threads`).Scan(&threads, &workspace); err != nil || threads != 1 || workspace != ws {
		t.Fatalf("threads %d workspace %q: %v", threads, workspace, err)
	}
	rows, err := db.Query(`SELECT id, thread_id, agent, agent_session_id FROM sessions ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	type session struct {
		id, thread    int64
		agent, native string
	}
	var sessions []session
	for rows.Next() {
		var s session
		if err := rows.Scan(&s.id, &s.thread, &s.agent, &s.native); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
	}
	rows.Close()
	want := []session{{firstSession, thread, fake.Name, ""}, {secondSession, thread, secondAgent, ""}, {backSession, thread, fake.Name, ""}}
	natives := map[string]bool{}
	for i := range sessions {
		natives[sessions[i].native] = true
		if i < len(want) {
			want[i].native = sessions[i].native
		}
	}
	if !slices.Equal(sessions, want) || len(natives) != 3 || natives[""] {
		t.Fatalf("sessions %+v, want %+v with three distinct native conversations", sessions, want)
	}
	turns, err := db.Query(`SELECT s.agent, s.id FROM turns u JOIN sessions s ON s.id = u.session_id ORDER BY u.id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for turns.Next() {
		var a string
		var sid int64
		if err := turns.Scan(&a, &sid); err != nil {
			t.Fatal(err)
		}
		got = append(got, a+"/"+strconv.FormatInt(sid, 10))
	}
	turns.Close()
	at := func(a string, sid int64) string { return a + "/" + strconv.FormatInt(sid, 10) }
	wantTurns := []string{
		at(fake.Name, firstSession),                                    // the order
		at(secondAgent, secondSession), at(secondAgent, secondSession), // the handoff, recall
		at(fake.Name, backSession), at(fake.Name, backSession), // the handoff, after the restart
	}
	if !slices.Equal(got, wantTurns) {
		t.Fatalf("turns %v, want %v", got, wantTurns)
	}
}
