package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// The authority refusals of the native /agent command of #2401 (#2800, a
// cut of #2162), through a real daemon with the fake surface and fake
// adapters: a valid switch sent by someone who is not the owner, and the
// owner's switch outside a worker thread, change nothing, also when the
// same commands are delivered again after a daemon restart. A distinct
// owner command in the same worker thread then switches it, so the
// refusals are not the fixture's doing.

// authorityMember is a person who may post in the scope, and is not the
// owner.
const authorityMember = "member-2"

// authorityMutation breaks the run on purpose, for the negative controls:
// each delivers a refused command as one that passes the guard would be,
// and must make the check that guards against it fail.
type authorityMutation int

const (
	// authorityAsIs delivers each command as the service would.
	authorityAsIs authorityMutation = iota
	// authorityOwnerGuardBypassed delivers the member's command as the
	// owner's.
	authorityOwnerGuardBypassed
	// authorityWorkerGuardBypassed delivers the owner's channel command in
	// the worker thread.
	authorityWorkerGuardBypassed
	// authorityRedeliveredAsOwner delivers the member's command again after
	// the restart, with its identity, as the owner's.
	authorityRedeliveredAsOwner
)

// The checks the negative controls aim at.
const (
	checkNonOwner     = "the non-owner's switch"
	checkOutsideOwner = "the owner's switch outside a worker thread"
	checkRedelivered  = "the refused commands delivered again"
)

func TestAgentCommandAuthorityRefusalsSurviveARestart(t *testing.T) {
	t.Parallel()
	if problem := runAgentCommandAuthority(t, authorityAsIs); problem != "" {
		t.Fatal(problem)
	}
}

// TestAgentCommandAuthorityNegativeControls runs the same test with a
// guard bypassed, and checks that it fails where it should.
func TestAgentCommandAuthorityNegativeControls(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		mutate authorityMutation
		want   string
	}{
		{"owner guard bypassed", authorityOwnerGuardBypassed, checkNonOwner},
		{"worker guard bypassed", authorityWorkerGuardBypassed, checkOutsideOwner},
		{"redelivered as the owner", authorityRedeliveredAsOwner, checkRedelivered},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			problem := runAgentCommandAuthority(t, c.mutate)
			if !strings.HasPrefix(problem, c.want+":") {
				t.Fatalf("with the guard bypassed the test reported %q, want a failure of %q", problem, c.want)
			}
			t.Logf("failed as it should: %s", problem)
		})
	}
}

// runAgentCommandAuthority drives the refused /agent commands through a
// daemon and a restart, then the valid one, and returns the first check
// that failed, starting with its name, or "".
func runAgentCommandAuthority(t *testing.T, mutate authorityMutation) string {
	t.Helper()
	first, second := newSwitchAgentFake(t), newSwitchAgentFake(t)
	p := newProcRoot(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"] = map[string]any{fake.Name: first.config(), secondAgent: second.config()}
		scope := cfg["scopes"].([]map[string]any)[0]
		scope["posters"] = append(scope["posters"].([]string), authorityMember)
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
	firstSession := idle()

	// The work no refused command may touch: a commit that was never
	// pushed and an untracked file in the workspace.
	switchGit(t, ws, "checkout", "-q", "-b", switchBranch)
	if err := os.WriteFile(filepath.Join(ws, "committed.txt"), []byte("committed, not pushed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	switchGit(t, ws, "add", "committed.txt")
	switchGit(t, ws, "commit", "-q", "-m", "work not pushed")
	if err := os.WriteFile(filepath.Join(ws, "untracked-sentinel"), []byte("untracked \x00 bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// state is everything a refused command must leave as it was: the
	// thread's sessions, agents, links, turns and handoffs, each adapter's
	// starts and conversations, and the workspace's bytes and refs.
	state := func() string {
		t.Helper()
		var b strings.Builder
		db := p.db(t)
		rows := func(what, query string) {
			t.Helper()
			r, err := db.Query(query)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			cols, _ := r.Columns()
			for r.Next() {
				v := make([]any, len(cols))
				ptr := make([]any, len(cols))
				for i := range v {
					ptr[i] = &v[i]
				}
				if err := r.Scan(ptr...); err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&b, "%s: %v\n", what, v)
			}
			if err := r.Err(); err != nil {
				t.Fatal(err)
			}
		}
		rows("thread", `SELECT id, scope, key, repo, started_by, workspace FROM threads ORDER BY id`)
		rows("workspace", `SELECT id, thread_id, path, remote, state FROM workspaces ORDER BY id`)
		rows("session", `SELECT id, thread_id, agent, agent_session_id, state, model, effort, first_input FROM sessions ORDER BY id`)
		rows("link", `SELECT id, thread_id, client, channel, thread, made_by, created_at FROM links ORDER BY id`)
		rows("turns", `SELECT count(*) FROM turns`)
		rows("pending", `SELECT count(*) FROM pending_inputs`)
		fmt.Fprintf(&b, "replaced: %d\n", len(p.events(t, "session_replaced", th)))
		for _, f := range []struct {
			name string
			fake switchAgentFake
		}{{"first", first}, {"second", second}} {
			fmt.Fprintf(&b, "%s agent: %d starts, %d handoffs\n", f.name, len(f.fake.starts(t)), f.fake.handoffs(t))
			for _, s := range f.fake.starts(t) {
				fmt.Fprintf(&b, "%s agent start %d: %q\n", f.name, s.pid, f.fake.inputs(t, s.pid))
			}
			entries, _ := os.ReadDir(f.fake.conversations)
			for _, e := range entries {
				c, err := os.ReadFile(filepath.Join(f.fake.conversations, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&b, "%s agent conversation %s: %s\n", f.name, e.Name(), authorityHash(c))
			}
		}
		b.WriteString(switchGit(t, ws, "for-each-ref", "--format=%(refname) %(objectname)"))
		b.WriteString(switchGit(t, ws, "symbolic-ref", "HEAD"))
		b.WriteString(switchGit(t, ws, "status", "--porcelain=v1", "--untracked-files=all", "--ignored"))
		err := filepath.WalkDir(ws, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(ws, path)
			if d.IsDir() {
				if rel == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			c, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "file %s %v %s\n", rel, info.Mode(), authorityHash(c))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	before := state()
	for _, part := range []string{"link: [", "file committed.txt", "file untracked-sentinel", "first agent: 1 starts, 0 handoffs", "second agent: 0 starts"} {
		if !strings.Contains(before, part) {
			t.Fatalf("the fixture has no %q:\n%s", part, before)
		}
	}
	unchanged := func(check string) string {
		t.Helper()
		if after := state(); after != before {
			return check + ": the state changed:\nbefore:\n" + before + "\nafter:\n" + after
		}
		return ""
	}

	owner := fakesurface.Person(e2eOwner)
	member := fakesurface.Person(authorityMember)
	toSecond := surface.Arg{Name: "agent", Value: secondAgent}
	// answers are the posts in conv that answer command id in place.
	answers := func(conv surface.Conversation, id string) []string {
		var out []string
		for _, c := range p.driver.Calls(conv) {
			if c.Op == fakesurface.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == id {
				out = append(out, c.Message.Text)
			}
		}
		return out
	}
	// handled returns once every command delivered before it was handled:
	// the service delivers in order and the front end handles one command
	// at a time, so the answer to a later /agent with no options shows it.
	handled := func() {
		t.Helper()
		probe := p.driver.InjectCommand(th, owner, "agent")
		eventually(t, "the answer to the status probe", 15*time.Second, func() bool { return len(answers(th, probe.ID)) == 1 })
		time.Sleep(500 * time.Millisecond) // for a start or input that should not come
	}
	// ignored counts the daemon's log lines that ignore command id as not
	// the owner's: the command reached the owner guard.
	ignored := func(id string) int {
		n := 0
		for _, l := range strings.Split(p.logged(), "\n") {
			if strings.Contains(l, "command ignored") && strings.Contains(l, "not the owner's") && slices.Contains(strings.Fields(l), "id="+id) {
				n++
			}
		}
		return n
	}

	// 1. The member, who may post in the scope, sends an otherwise valid
	// switch in the idle worker thread: it is ignored, and nothing changes.
	author := member
	if mutate == authorityOwnerGuardBypassed {
		author = owner
	}
	nonOwner := p.driver.InjectCommand(th, author, "agent", toSecond)
	nonOwner.Author = member // its identity, delivered again below
	handled()
	if problem := unchanged(checkNonOwner); problem != "" {
		return problem
	}
	if got := answers(th, nonOwner.ID); len(got) != 0 {
		return checkNonOwner + ": answered " + strconv.Quote(strings.Join(got, " | "))
	}
	if n := ignored(nonOwner.ID); n != 1 {
		t.Fatalf("the member's command was ignored as not the owner's %d times, want 1:\n%s", n, p.logged())
	}

	// 2. The owner sends the same switch in the channel, outside any worker
	// thread: it is refused in place, and no replacement starts.
	where := c1
	if mutate == authorityWorkerGuardBypassed {
		where = th
	}
	outside := p.driver.InjectCommand(where, owner, "agent", toSecond)
	outside.Conv, outside.Reply = c1, &surface.MessageRef{Conv: c1, ID: outside.ID}
	handled()
	if problem := unchanged(checkOutsideOwner); problem != "" {
		return problem
	}
	refusal := answers(c1, outside.ID)
	if len(refusal) != 1 || !strings.Contains(refusal[0], "This is no worker thread") || !strings.Contains(refusal[0], "Nothing was changed.") {
		return checkOutsideOwner + ": answered " + strconv.Quote(strings.Join(refusal, " | ")) + ", want the one not-a-worker refusal"
	}

	// 3. The daemon restarts, and both refused commands are delivered
	// again with their identities: still nothing changes, the member's is
	// still ignored, and the owner's is not answered a second time.
	p.restart(t)
	if got := idle(); got != firstSession {
		t.Fatalf("after the restart the thread's session is %d, was %d", got, firstSession)
	}
	if problem := unchanged(checkRedelivered); problem != "" {
		t.Fatalf("the restart alone changed the state: %s", problem)
	}
	again := nonOwner
	if mutate == authorityRedeliveredAsOwner {
		again.Author = owner
	}
	p.svc.Command(again)
	p.svc.Command(outside)
	handled()
	if problem := unchanged(checkRedelivered); problem != "" {
		return problem
	}
	if got := answers(th, nonOwner.ID); len(got) != 0 {
		return checkRedelivered + ": the member's command was answered " + strconv.Quote(strings.Join(got, " | "))
	}
	if n := ignored(nonOwner.ID); n != 2 {
		return checkRedelivered + ": the member's command was ignored as not the owner's " + strconv.Itoa(n) + " times in all, want 2"
	}
	if got := answers(c1, outside.ID); !slices.Equal(got, refusal) {
		return checkRedelivered + ": the owner's channel command was answered " + strconv.Quote(strings.Join(got, " | ")) + ", want only the first refusal"
	}

	// 4. The control: a distinct owner command in the same worker thread
	// switches it to the second agent, in the same workspace, with the one
	// handoff as the replacement's input.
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
	var agentName string
	var sessions int
	if err := p.db(t).QueryRow(`SELECT (SELECT agent FROM sessions WHERE id = ? AND thread_id = ?), (SELECT count(*) FROM sessions)`,
		secondSession, thread).Scan(&agentName, &sessions); err != nil || agentName != secondAgent || sessions != 2 || secondSession == firstSession {
		t.Fatalf("the owner's switch: session %d on %q of %d sessions: %v", secondSession, agentName, sessions, err)
	}
	if d, w := switchReal(t, start.dir), switchReal(t, ws); d != w {
		t.Fatalf("the replacement runs in %q, the workspace is %q", start.dir, ws)
	}
	if ins := second.inputs(t, start.pid); len(ins) != 1 || !strings.HasPrefix(ins[0], switchHandoffStart) {
		t.Fatalf("the replacement's inputs %q, want the one handoff", ins)
	}
	if first.handoffs(t) != 0 || second.handoffs(t) != 1 || len(p.events(t, "session_replaced", th)) != 1 {
		t.Fatalf("handoffs: first agent %d, second %d; %d session_replaced events", first.handoffs(t), second.handoffs(t),
			len(p.events(t, "session_replaced", th)))
	}
	if got := answers(th, valid.ID); len(got) != 0 {
		t.Fatalf("the switch was answered %q; its only notice is the thread's switched-agent line", got)
	}
	return ""
}

// authorityHash is the hex SHA-256 of b.
func authorityHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
