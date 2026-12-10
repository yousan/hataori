package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
)

// secondWorkerAgent configures secondAgent next to the fake one, with a
// model of its own; the scope's agent stays the fake one.
func secondWorkerAgent(cfg map[string]any) {
	cfg["agent"] = fake.Name
	ads := cfg["adapters"].(map[string]any)
	c := ads[fake.Name].(fake.Config)
	ads[secondAgent] = map[string]any{"command": c.Command, "env": c.Env, "conversations": c.Conversations, "model": "second-model"}
}

// startsOn is the supervisor's start_thread with agent, none when empty.
func (wt *wakeTest) startsOn(agent, script string) string {
	if agent == "" {
		return wt.startsThread(script)
	}
	return fmt.Sprintf("mcp start_thread {\"repo\": %q, \"text\": %q, \"agent\": %q}", wt.repo, script, agent)
}

// The acceptance criteria of #2140: start_thread runs the thread on the
// agent it names, on the scope's agent when it names none, and refuses an
// agent the scope may not use before anything is made, naming those it may.
func TestSupervisorStartsWorkerOnNamedAgent(t *testing.T) {
	t.Parallel()
	wt := newWakeTest(t, budget(0, 0, 0), autonomy("act"), secondWorkerAgent)
	stop, owner, sv := wt.start(t)
	defer stop()
	ctx := context.Background()

	// Refused first, so that nothing of the repository exists yet.
	var threads int
	wt.db.QueryRow(`SELECT count(*) FROM threads`).Scan(&threads)
	a := sendAndRead(t, owner, sv.ID, "r1", wt.startsOn("codex-elsewhere", "reply refused"))
	if !strings.HasPrefix(a, "mcp error:") || !strings.Contains(a, `agent "codex-elsewhere"`) ||
		!strings.Contains(a, "it may use: "+fake.Name+", "+secondAgent) {
		t.Fatalf("start_thread with an agent the scope may not use answered %q, want a refusal naming %s and %s", a, fake.Name, secondAgent)
	}
	time.Sleep(300 * time.Millisecond) // a start that went through would have its thread by now
	var after int
	wt.db.QueryRow(`SELECT count(*) FROM threads`).Scan(&after)
	if after != threads {
		t.Fatalf("%d threads after the refused start, want %d", after, threads)
	}
	if mirrored(t, wt.r.root, wt.repo) {
		t.Fatal("the refused start cloned the repository")
	}
	if ws, _ := os.ReadDir(filepath.Join(wt.r.root, "workspaces")); len(ws) != 0 {
		t.Fatalf("the refused start made workspaces: %v", ws)
	}

	started := func(answer string) control.ThreadInfo {
		t.Helper()
		m := startedThread.FindStringSubmatch(answer)
		if m == nil {
			t.Fatalf("start_thread answered %q, want a started thread", answer)
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		id := control.ThreadID(n)
		wt.ended(t, id, 1)
		d, err := owner.Thread(ctx, id, 0, control.MaxEvents)
		if err != nil {
			t.Fatal(err)
		}
		var agent string
		if err := wt.db.QueryRow(`SELECT agent FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1`, int64(id)).Scan(&agent); err != nil {
			t.Fatal(err)
		}
		if agent != d.Agent {
			t.Fatalf("thread %d: its session runs %q, the thread says %q", id, agent, d.Agent)
		}
		return d.ThreadInfo
	}
	if th := started(sendAndRead(t, owner, sv.ID, "s1", wt.startsOn(secondAgent, "reply on the second"))); th.Agent != secondAgent || th.Model != "second-model" {
		t.Fatalf("the thread started with agent %q: agent %q, model %q; want %q, second-model", secondAgent, th.Agent, th.Model, secondAgent)
	}
	if th := started(sendAndRead(t, owner, sv.ID, "s2", wt.startsOn("", "reply on the default"))); th.Agent != fake.Name {
		t.Fatalf("the thread started without agent runs %q, want the scope's %q", th.Agent, fake.Name)
	}
}

// Under propose the proposal shows the agent, and approving it starts the
// thread on that agent.
func TestSupervisorProposesWorkerOnNamedAgent(t *testing.T) {
	t.Parallel()
	wt := newWakeTest(t, budget(0, 0, 0), autonomy("propose"), secondWorkerAgent)
	stop, owner, sv := wt.start(t)
	defer stop()
	if a := sendAndRead(t, owner, sv.ID, "q1", wt.startsOn(secondAgent, "reply proposed")); !strings.Contains(a, "Proposed as proposal 1") {
		t.Fatalf("start_thread under propose: %s", a)
	}
	f := &svAutonomy{wt: wt, owner: owner, sv: sv}
	f.conv.Channel, f.conv.Thread = sv.Links[0].Channel, sv.Links[0].Thread
	q := f.shown(t, 1)
	if !strings.Contains(q.Message.Text, "(agent "+secondAgent+", model second-model)") {
		t.Fatalf("the proposal does not show the agent:\n%s", q.Message.Text)
	}
	f.press(t, q, e2eHook, "Approve")
	w := wt.newest(t, 0)
	wt.ended(t, w, 1)
	d, err := owner.Thread(context.Background(), w, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Agent != secondAgent || d.Model != "second-model" {
		t.Fatalf("the approved start runs agent %q, model %q; want %q, second-model", d.Agent, d.Model, secondAgent)
	}
}
