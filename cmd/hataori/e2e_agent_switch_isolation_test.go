package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// Two idle workers switch agents through one real daemon (#2799, part of
// #2146): each in its own scope, with its own order, report, branch,
// commit and workspace. The one-worker proof is
// TestAgentSwitchThroughTheDaemonKeepsTheThreadAndItsWork; this one checks
// the boundary between two workers: neither replacement inherits the other
// worker's order, report, work or conversation, and a restart and a replay
// of both requests repeat nothing.

// isoWorker is one of the two workers: its scope, its unique markers and,
// once it runs, its thread and workspace.
type isoWorker struct {
	name    string // for messages
	channel surface.Conversation
	from    string // the agent the worker starts on
	to      string // the agent it switches to
	key     string // the switch request's key

	order   string // a line of its order and of nothing else
	report  string // its final reply
	branch  string // its workspace's branch
	head    string // its workspace's head commit (#2932)
	commit  string // the message of its commit that is not pushed
	sentry  string // the content of its untracked file
	chat    surface.Conversation
	thread  int64
	ws      string
	handoff string // its handoff, composed before either switch
}

// isoReplacement is what the adapter of a worker's new agent recorded of
// the replacement it started: the start and every input it took.
type isoReplacement struct {
	start  switchStart
	env    []string
	inputs []string
}

// isoStartIn returns the one start of f's program whose directory is ws,
// once there is one with an input; it fails when there are two.
func isoStartIn(t *testing.T, f switchAgentFake, ws string) isoReplacement {
	t.Helper()
	var r isoReplacement
	eventually(t, "a start with its input in "+ws, 15*time.Second, func() bool {
		var in []switchStart
		for _, s := range f.starts(t) {
			if switchReal(t, s.dir) == switchReal(t, ws) {
				in = append(in, s)
			}
		}
		if len(in) > 1 {
			t.Fatalf("%d starts in %s: %+v", len(in), ws, in)
		}
		if len(in) == 0 {
			return false
		}
		r.start = in[0]
		r.inputs = f.inputs(t, r.start.pid)
		return len(r.inputs) > 0
	})
	b, err := os.ReadFile(filepath.Join(f.record, "start-"+strconv.Itoa(r.start.pid)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Env []string }
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	r.env = s.Env
	return r
}

// isoProblems lists what is wrong with r as the replacement of w, the
// other worker being other: r must have run in w's workspace, in a new
// native conversation that is none of known, and taken w's handoff as its
// one input, with w's order, report, branch and history pointer, and none
// of other's markers in its input, arguments, environment or directory.
// It is empty when r is w's own, isolated replacement.
func isoProblems(t *testing.T, w, other isoWorker, r isoReplacement, known map[string]bool) []string {
	t.Helper()
	var out []string
	if switchReal(t, r.start.dir) != switchReal(t, w.ws) {
		out = append(out, fmt.Sprintf("it runs in %q, not the workspace %q", r.start.dir, w.ws))
	}
	if v, ok := switchFlag(r.start.args, "--resume"); ok {
		out = append(out, fmt.Sprintf("it resumed the conversation %q", v))
	}
	if v, ok := switchFlag(r.start.args, "--session"); !ok || v == "" {
		out = append(out, "it started no new conversation")
	} else if known[v] {
		out = append(out, fmt.Sprintf("its conversation %q is an earlier one", v))
	}
	if len(r.inputs) != 1 {
		out = append(out, fmt.Sprintf("it took %d inputs, want the one handoff: %q", len(r.inputs), r.inputs))
	}
	first := ""
	if len(r.inputs) > 0 {
		first = r.inputs[0]
	}
	if first != w.handoff {
		out = append(out, fmt.Sprintf("its first input is not %s's handoff:\n%s\nwant:\n%s", w.name, first, w.handoff))
	}
	for _, own := range []string{switchHandoffStart, switchHistoryRead, "Original order:\n", w.order,
		"Last replies, oldest first:\n---\n" + w.report + "\n", "Branch: " + w.branch + "\n", "Head commit: " + w.head + "\n"} {
		if strings.Count(first, own) != 1 {
			out = append(out, fmt.Sprintf("its first input has %q %d times, want once", own, strings.Count(first, own)))
		}
	}
	everything := strings.Join(append(append(append([]string{first, r.start.dir}, r.start.args...), r.env...), r.inputs...), "\n")
	for _, foreign := range []struct{ what, marker string }{
		{"order", other.order}, {"report", other.report}, {"branch", other.branch}, {"head commit", other.head},
		{"commit", other.commit}, {"untracked file", other.sentry},
		{"workspace", other.ws}, {"workspace", switchReal(t, other.ws)},
	} {
		if strings.Contains(everything, foreign.marker) {
			out = append(out, fmt.Sprintf("it has %s's %s marker %q", other.name, foreign.what, foreign.marker))
		}
	}
	return out
}

func TestAgentSwitchOfTwoIdleWorkersThroughTheDaemonKeepsThemApart(t *testing.T) {
	t.Parallel()
	first, second := newSwitchAgentFake(t), newSwitchAgentFake(t)
	fakes := map[string]switchAgentFake{fake.Name: first, secondAgent: second}
	alpha := &isoWorker{name: "alpha", channel: c1, from: fake.Name, to: secondAgent, key: "alpha-switch",
		order: "note alpha-order-2799", report: "alpha-report-2799", branch: "alpha-branch-2799",
		commit: "alpha-commit-2799", sentry: "alpha-untracked-2799 \x00 bytes\n"}
	beta := &isoWorker{name: "beta", channel: surface.Conversation{Channel: "c2"}, from: secondAgent, to: fake.Name, key: "beta-switch",
		order: "note beta-order-2799", report: "beta-report-2799", branch: "beta-branch-2799",
		commit: "beta-commit-2799", sentry: "beta-untracked-2799 \x00 bytes\n"}
	workers := []*isoWorker{alpha, beta}

	p := newProcRoot(t, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"] = map[string]any{fake.Name: first.config(), secondAgent: second.config()}
		cfg["scopes"] = append(cfg["scopes"].([]map[string]any), map[string]any{"key": beta.channel.Channel,
			"client": remoteSurface, "enabled": true, "posters": []string{e2eHook}, "agent": secondAgent})
	})
	p.start(t)
	eventually(t, "the second scope's first catch-up", 10*time.Second, func() bool {
		var n int
		p.db(t).QueryRow(`SELECT count(*) FROM chat_inbound WHERE channel = ? AND since > 0`, beta.channel.Channel).Scan(&n)
		return n == 1
	})

	// Each worker's order, in its own scope with its own repository.
	for _, w := range workers {
		p.in(w.channel, "!go repo:"+bareRepo(t)+" "+w.order+"\nreply "+w.report)
		eventually(t, w.name+"'s thread", 15*time.Second, func() bool {
			for _, c := range p.driver.Calls(w.channel) {
				if c.Op == fakesurface.OpOpenThread {
					w.chat = c.Opened
					return true
				}
			}
			return false
		})
		p.posted(t, w.chat, w.report)
		if err := p.db(t).QueryRow(`SELECT id, workspace FROM threads WHERE scope = ?`, w.channel.Channel).Scan(&w.thread, &w.ws); err != nil || w.ws == "" {
			t.Fatalf("%s's thread %d workspace %q: %v", w.name, w.thread, w.ws, err)
		}
	}
	if alpha.thread == beta.thread || switchReal(t, alpha.ws) == switchReal(t, beta.ws) {
		t.Fatalf("the workers share a thread or workspace: %+v %+v", alpha, beta)
	}

	// newest returns w's newest session and its agent once it is idle with
	// nothing in flight, as a switch needs.
	newest := func(w *isoWorker) (sid int64, agentName string) {
		t.Helper()
		eventually(t, w.name+" to be idle", 15*time.Second, func() bool {
			var state string
			var busy int
			if p.db(t).QueryRow(`SELECT s.id, s.agent, s.state,
				(SELECT count(*) FROM turns WHERE session_id = s.id AND ended_at IS NULL) +
				(SELECT count(*) FROM pending_inputs WHERE session_id = s.id)
				FROM sessions s WHERE s.thread_id = ? ORDER BY s.id DESC LIMIT 1`, w.thread).Scan(&sid, &agentName, &state, &busy) != nil {
				return false
			}
			return control.State(state) == control.Idle && busy == 0
		})
		return sid, agentName
	}
	originals := map[*isoWorker]int64{}
	for _, w := range workers {
		sid, a := newest(w)
		if a != w.from {
			t.Fatalf("%s runs on %q, want %q", w.name, a, w.from)
		}
		originals[w] = sid
	}

	// Each worker's work: a branch with a commit that was never pushed and
	// an untracked file, all its own.
	for _, w := range workers {
		switchGit(t, w.ws, "checkout", "-q", "-b", w.branch)
		if err := os.WriteFile(filepath.Join(w.ws, "committed.txt"), []byte(w.commit+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		switchGit(t, w.ws, "add", "committed.txt")
		switchGit(t, w.ws, "commit", "-q", "-m", w.commit)
		if err := os.WriteFile(filepath.Join(w.ws, "untracked-sentinel"), []byte(w.sentry), 0o600); err != nil {
			t.Fatal(err)
		}
		if remote := switchGit(t, w.ws, "branch", "-r", "--contains", "HEAD"); strings.TrimSpace(remote) != "" {
			t.Fatalf("%s's fixture commit is on %q already", w.name, remote)
		}
	}
	// work is everything of w's that a switch must leave alone: its refs,
	// branch, status, files, the commit's message and its chat links.
	work := func(w *isoWorker) string {
		t.Helper()
		var b strings.Builder
		b.WriteString(switchGit(t, w.ws, "for-each-ref", "--format=%(refname) %(objectname) %(subject)"))
		b.WriteString(switchGit(t, w.ws, "symbolic-ref", "HEAD"))
		b.WriteString(switchGit(t, w.ws, "status", "--porcelain=v1", "--untracked-files=all", "--ignored"))
		for _, f := range []string{"committed.txt", "untracked-sentinel"} {
			c, err := os.ReadFile(filepath.Join(w.ws, f))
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
			if json.Unmarshal([]byte(l), &x) == nil && x.Thread == w.thread {
				b.WriteString("links: " + string(x.Links) + "\n")
			}
		}
		return b.String()
	}
	before := map[*isoWorker]string{}
	for _, w := range workers {
		before[w] = work(w)
		if !strings.Contains(before[w], "links: [") || !strings.Contains(before[w], w.chat.Thread) ||
			!strings.Contains(before[w], w.branch) || !strings.Contains(before[w], w.commit) {
			t.Fatalf("%s's work is not in the fixture:\n%s", w.name, before[w])
		}
	}
	unchanged := func(when string) {
		t.Helper()
		for _, w := range workers {
			if after := work(w); after != before[w] {
				t.Fatalf("%s changed %s's work:\nbefore:\n%s\nafter:\n%s", when, w.name, before[w], after)
			}
		}
	}

	client, err := wire.Dial(p.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { client.Close() }()
	ctx := context.Background()
	for _, w := range workers {
		w.head = strings.TrimSpace(switchGit(t, w.ws, "rev-parse", "HEAD"))
		if w.handoff, err = handoff.Compose(ctx, p.db(t), control.ThreadID(w.thread), handoff.Facts{Branch: w.branch, Head: w.head}); err != nil {
			t.Fatal(err)
		}
	}
	// The native conversations before the switches.
	natives := func() map[string]bool {
		t.Helper()
		out := map[string]bool{}
		rows, err := p.db(t).Query(`SELECT agent_session_id FROM sessions`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			out[n] = true
		}
		return out
	}
	known := natives()
	if len(known) != 2 || known[""] {
		t.Fatalf("the native conversations before the switches: %v", known)
	}
	conversations := func(f switchAgentFake) map[string]string {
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
	convBefore := map[string]map[string]string{fake.Name: conversations(first), secondAgent: conversations(second)}

	// Both switches, interleaved: the worker started last switches first,
	// and the other one's request comes before the first replacement has
	// taken its handoff.
	requests := map[*isoWorker]control.SwitchAgentRequest{}
	switched := map[*isoWorker]int64{}
	for _, w := range []*isoWorker{beta, alpha} {
		requests[w] = control.SwitchAgentRequest{ID: control.ThreadID(w.thread), Key: w.key, Agent: w.to}
		sid, err := client.SwitchAgent(ctx, requests[w])
		if err != nil {
			t.Fatalf("switch %s to %s: %v", w.name, w.to, err)
		}
		switched[w] = sid
	}
	replacements := map[*isoWorker]isoReplacement{}
	for _, w := range workers {
		replacements[w] = isoStartIn(t, fakes[w.to], w.ws)
		if sid, a := newest(w); sid != switched[w] || a != w.to || sid == originals[w] {
			t.Fatalf("%s's newest session is %d on %q; the switch returned %d on %q", w.name, sid, a, switched[w], w.to)
		}
	}
	other := map[*isoWorker]*isoWorker{alpha: beta, beta: alpha}
	for _, w := range workers {
		if problems := isoProblems(t, *w, *other[w], replacements[w], known); len(problems) != 0 {
			t.Fatalf("%s's replacement:\n%s", w.name, strings.Join(problems, "\n"))
		}
	}
	// The control: the same checks, given the other worker's records, fail
	// on that worker's own markers. Were a replacement to take the other
	// worker's handoff, the checks above would fail the same way.
	for _, w := range workers {
		problems := strings.Join(isoProblems(t, *w, *other[w], replacements[other[w]], known), "\n")
		for _, want := range []string{
			"its first input is not " + w.name + "'s handoff",
			"it has " + other[w].name + "'s order marker",
			"it has " + other[w].name + "'s report marker",
			"it has " + other[w].name + "'s branch marker",
			"it has " + other[w].name + "'s workspace marker",
		} {
			if !strings.Contains(problems, want) {
				t.Fatalf("the control gave %s's replacement records to %s, and the checks do not say %q:\n%s",
					other[w].name, w.name, want, problems)
			}
		}
	}
	// No one opened an earlier conversation: each adapter's original one is
	// as it was, beside its replacement's new one.
	for name, f := range fakes {
		got := conversations(f)
		for k, v := range convBefore[name] {
			if got[k] != v {
				t.Fatalf("%s's conversation %s changed: %q, was %q", name, k, got[k], v)
			}
		}
		if len(got) != len(convBefore[name])+1 {
			t.Fatalf("%s's conversations: %v, were %v", name, got, convBefore[name])
		}
	}
	after := natives()
	if len(after) != 4 || after[""] {
		t.Fatalf("the native conversations after the switches: %v, want four distinct ones", after)
	}
	if first.handoffs(t) != 1 || second.handoffs(t) != 1 || len(first.starts(t)) != 2 || len(second.starts(t)) != 2 {
		t.Fatalf("after the switches: %s %d starts %d handoffs, %s %d starts %d handoffs; want 2 and 1 each",
			fake.Name, len(first.starts(t)), first.handoffs(t), secondAgent, len(second.starts(t)), second.handoffs(t))
	}
	unchanged("the switches")

	// A restart of the daemon, then each exact request again, in the same
	// order: each is the switch made before, and nothing starts again.
	p.restart(t)
	client.Close()
	if client, err = wire.Dial(p.root); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*isoWorker{beta, alpha} {
		again, err := client.SwitchAgent(ctx, requests[w])
		if err != nil || again != switched[w] {
			t.Fatalf("%s's repeated switch: session %d, %v; want %d", w.name, again, err, switched[w])
		}
	}
	time.Sleep(500 * time.Millisecond) // for a start or input that should not come
	if first.handoffs(t) != 1 || second.handoffs(t) != 1 || len(first.starts(t)) != 2 || len(second.starts(t)) != 2 {
		t.Fatalf("after the repeats: %s %d starts %d handoffs, %s %d starts %d handoffs; want 2 and 1 each",
			fake.Name, len(first.starts(t)), first.handoffs(t), secondAgent, len(second.starts(t)), second.handoffs(t))
	}
	for _, w := range workers {
		if sid, a := newest(w); sid != switched[w] || a != w.to {
			t.Fatalf("after the restart %s's newest session is %d on %q, want %d on %q", w.name, sid, a, switched[w], w.to)
		}
		r := replacements[w]
		if got := fakes[w.to].inputs(t, r.start.pid); len(got) != 1 || got[0] != w.handoff {
			t.Fatalf("after the restart %s's replacement took %q", w.name, got)
		}
		var sessions int
		if err := p.db(t).QueryRow(`SELECT count(*) FROM sessions WHERE thread_id = ?`, w.thread).Scan(&sessions); err != nil || sessions != 2 {
			t.Fatalf("%s has %d sessions, want 2: %v", w.name, sessions, err)
		}
	}
	if got := natives(); len(got) != 4 {
		t.Fatalf("the native conversations after the restart: %v", got)
	}
	unchanged("the restart and the repeated switches")
}
