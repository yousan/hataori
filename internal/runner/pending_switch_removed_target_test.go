package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// notAppliedSwitches returns the reasons of the thread's agent_switch
// notices with state not_applied, oldest first.
func notAppliedSwitches(t *testing.T, st *store.Store) []string {
	t.Helper()
	rows, err := st.DB.Query(`SELECT data FROM events WHERE kind='agent_switch' ORDER BY pos`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var reasons []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var d map[string]string
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			t.Fatal(err)
		}
		if d["state"] == "not_applied" {
			reasons = append(reasons, d["reason"])
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return reasons
}

// A pending switch whose target agent is gone from the configuration after
// a restart is checked again at application, refused once, and the input
// held behind it runs on the original agent (acceptance rows M4 and P5).
func TestPendingAgentSwitchToRemovedAgentAfterRestart(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{inputs: map[string][]string{}}
	o := options{conversations: t.TempDir(), wrap: func(a agent.Adapter) agent.Adapter { rec.Adapter = a; return rec }}
	f := newFixture(t, o)
	switchCaller := func(_ context.Context, old control.Caller, scope, repo string) (control.Caller, error) {
		return control.Caller{From: old.From, Scopes: []string{scope}, May: all}, nil
	}
	f.core.SwitchCaller = switchCaller
	f.core.Agents = map[string]core.AgentDefaults{"fake": {}, "other": {}}
	f.run.Adapters["other"] = f.run.Adapters["fake"]

	f.start("tool held 2s\nreply original-completed")
	waitFor(t, "the original turn running", 10*time.Second, f.has("tool_started", 1))
	caller := control.Caller{From: ownerFrom, Scopes: []string{"s"}, May: all}
	if err := f.core.RequestAgentSwitch(ctx, caller, control.SwitchAgentRequest{ID: thread, Key: "switch-one", Agent: "other"}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"queued-first", "queued-first", "queued-second"} {
		if err := owner(f.core).Send(ctx, thread, key, control.Input{Text: "reply " + key}, control.Interrupt); err != nil {
			t.Fatal(err)
		}
	}
	var held int
	f.st.DB.QueryRow(`SELECT count(*) FROM agent_switch_inputs`).Scan(&held)
	if held != 2 || len(rec.of(f.root, 1)) != 1 {
		t.Fatalf("held=%d given=%q: the inputs were not held behind the switch", held, rec.of(f.root, 1))
	}

	// The restart's configuration no longer has the target agent. The
	// original turn is still running when it happens.
	if counts(t, f.st)["tool_ended"] != 0 {
		t.Fatal("the original turn ended before the restart")
	}
	st, c, r := f.st, f.core, f.run
	rebuild := func() {
		t.Helper()
		r.Close()
		nextStore, nextCore, nextRunner, err := build(f.root, o, f.log)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { nextRunner.Close(); nextStore.Close() })
		st, c, r = nextStore, nextCore, nextRunner
		c.SwitchCaller = switchCaller
		c.Agents = map[string]core.AgentDefaults{"fake": {}}
		if err := r.Reconnect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := c.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rebuild()
	// The request is checked at application, not at load.
	var pendingAfterLoad int
	if err := st.DB.QueryRow(`SELECT count(*) FROM pending_agent_switches`).Scan(&pendingAfterLoad); err != nil {
		t.Fatal(err)
	}
	if pendingAfterLoad != 1 || len(notAppliedSwitches(t, st)) != 0 {
		t.Fatalf("after load: pending=%d not-applied=%q", pendingAfterLoad, notAppliedSwitches(t, st))
	}

	runSwitches := func(what string, cond func() bool) {
		t.Helper()
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); c.RunAgentSwitches(runCtx) }()
		defer func() { cancel(); <-done }()
		waitFor(t, what, 20*time.Second, cond)
	}
	// A switch that applied, or a second notice, ends the wait early; check
	// then says which.
	runSwitches("the held inputs' turns on the original agent", func() bool {
		events := counts(t, st)
		return events["turn_ended"] >= 3 || events["session_replaced"] != 0 || len(notAppliedSwitches(t, st)) > 1
	})

	check := func(when string) {
		t.Helper()
		events := counts(t, st)
		if events["session_replaced"] != 0 || events["stop"] != 0 {
			t.Fatalf("%s: events: %v\n%s", when, events, f.log.String())
		}
		if got := notAppliedSwitches(t, st); len(got) != 1 || got[0] != "agent_not_configured" {
			t.Fatalf("%s: not-applied notices: %q", when, got)
		}
		var sessions, pending, requests, queued int
		st.DB.QueryRow(`SELECT (SELECT count(*) FROM sessions),(SELECT count(*) FROM pending_agent_switches),(SELECT count(*) FROM pending_agent_switch_requests),(SELECT count(*) FROM agent_switch_inputs)`).Scan(&sessions, &pending, &requests, &queued)
		if sessions != 1 || pending != 0 || requests != 0 || queued != 0 {
			t.Fatalf("%s: sessions=%d pending=%d requests=%d held=%d", when, sessions, pending, requests, queued)
		}
		given := rec.of(f.root, 1)
		if len(given) != 3 || !strings.HasPrefix(given[0], "tool held 2s") || given[1] != "reply queued-first" || given[2] != "reply queued-second" {
			t.Fatalf("%s: original agent's input: %q", when, given)
		}
		// One session and no replacement: no other agent was started.
		if got := rec.of(f.root, 2); len(got) != 0 {
			t.Fatalf("%s: a second session's input: %q", when, got)
		}
	}
	check("after the held inputs")

	// Further switch passes, and another restart, say nothing more.
	for range 3 {
		if err := c.ApplyAgentSwitches(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check("after further passes")
	rebuild()
	for range 3 {
		if err := c.ApplyAgentSwitches(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check("after another restart")
}
