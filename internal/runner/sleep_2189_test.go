package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/session"
)

// A completed turn left a background task that never ends and never gives
// news, as a watch loop that matches its own command line: once the session
// reported nothing for the completed wait, the idle period puts it to sleep,
// stops its agent and logs why (#2189).
func TestCompletedTurnsBackgroundWithoutNewsSleeps(t *testing.T) {
	const wait = 2 * time.Second
	f := newFixture(t, options{idlePeriod: 200 * time.Millisecond, background: time.Hour, completed: wait})
	f.start("background 60s\nreply started")
	waitFor(t, "the turn's end", 15*time.Second, f.has("turn_ended", 1))
	var ended, background int64
	var status string
	f.st.DB.QueryRow(`SELECT ended_at, background, status FROM turns`).Scan(&ended, &background, &status)
	if background != 1 || status != session.Completion {
		t.Fatalf("the turn ended %s with %d background tasks, want completion with 1", status, background)
	}
	if slept, err := f.run.Sleep(context.Background(), thread); err != nil || slept {
		t.Fatalf("Sleep within the wait: %v, %v", slept, err)
	}
	waitFor(t, "the sleep", wait+15*time.Second, func() bool { return sessionState(t, f.st, 1) == "asleep" })
	var slept int64
	f.st.DB.QueryRow(`SELECT updated_at FROM sessions`).Scan(&slept)
	if d := time.Duration(slept-ended) * time.Millisecond; d < wait {
		t.Fatalf("asleep %v after the turn's end, want at least %v", d, wait)
	}
	waitFor(t, "the agent's end", 15*time.Second, func() bool { return !agentAlive(t, f.root, 1) })
	if l := f.log.String(); !strings.Contains(l, "asleep with background tasks that gave no news") || !strings.Contains(l, "background=1") {
		t.Fatalf("the log does not say why the session was put to sleep:\n%s", l)
	}
}

// A completed turn's background task that still gives news, as a subagent's
// tools do, keeps the session awake past the completed wait; the wait counts
// from its last news.
func TestCompletedTurnsBackgroundWithNewsStaysAwake(t *testing.T) {
	const wait = 1500 * time.Millisecond
	f := newFixture(t, options{idlePeriod: 200 * time.Millisecond, background: time.Hour, completed: wait})
	f.start("background 60s\nreply started")
	waitFor(t, "the turn's end", 15*time.Second, f.has("turn_ended", 1))
	ctx := context.Background()
	var seq uint64
	f.st.DB.QueryRow(`SELECT last_seq FROM sessions WHERE id = 1`).Scan(&seq)
	for i := range 15 { // 4.5 s of news, three times the wait
		ev := agent.Event{Kind: agent.ToolStarted, Seq: seq + 1000 + uint64(i), ID: fmt.Sprintf("tool-%d", i), Tool: "Bash", Parent: "sub-1"}
		if err := f.run.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: ev}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		if s := sessionState(t, f.st, 1); s != "idle" {
			t.Fatalf("with news %d: the session is %s, want idle", i, s)
		}
	}
	if n := counts(t, f.st)["tool_started"]; n < 15 {
		t.Fatalf("%d tool_started events, want at least 15", n)
	}
	if !agentAlive(t, f.root, 1) {
		t.Fatal("the agent ended while its background task gave news")
	}
	var last int64
	f.st.DB.QueryRow(`SELECT updated_at FROM sessions`).Scan(&last)
	waitFor(t, "the sleep", wait+15*time.Second, func() bool { return sessionState(t, f.st, 1) == "asleep" })
	var slept int64
	f.st.DB.QueryRow(`SELECT updated_at FROM sessions`).Scan(&slept)
	if d := time.Duration(slept-last) * time.Millisecond; d < wait {
		t.Fatalf("asleep %v after the last news, want at least %v", d, wait)
	}
}
