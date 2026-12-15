package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface/fake"
)

func TestTurnStatusCardStartsBeforeQuietGap(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	f.showing(t)
	waitFor(t, "the turn status card at turn start", func() bool {
		for _, c := range f.driver.Calls(f.conv(id)) {
			if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "Steps:") && len(c.Message.Choices) == 1 && c.Message.Choices[0].Label == "Stop" {
				if !c.Message.Quiet || len(c.Message.Notify) != 0 {
					t.Fatal("status card pinged")
				}
				return true
			}
		}
		return false
	})
}

// statusPost identifies the dedicated decoration row in shared text assertions.
func statusPost(c fake.Call) bool {
	_, part, ok := strings.Cut(c.Key, ".")
	if !ok {
		return false
	}
	part, _, _ = strings.Cut(part, "@")
	n, err := strconv.Atoi(part)
	return err == nil && n >= linePart
}

func cardCalls(f *front, id control.ThreadID) []fake.Call {
	var out []fake.Call
	var ref string
	for _, c := range f.driver.Calls(f.conv(id)) {
		if c.Op == fake.OpPost && statusPost(c) {
			ref = c.Ref.ID
			out = append(out, c)
		} else if c.Op == fake.OpEdit && c.Ref.ID == ref {
			out = append(out, c)
		}
	}
	return out
}

func TestStatusCardCoalescesThirtyToolsAndFinishes(t *testing.T) {
	c := &clock{t: t0}
	f := newFront(t, workspaces{}, withClock(c))
	id, _ := f.started(t)
	f.at(t, id, 0, "turn_started", map[string]any{"turn": 1, "by": "agent"})
	for i := 0; i < 30; i++ {
		f.at(t, id, 0, "tool_started", map[string]any{"id": fmt.Sprint(i), "tool": fmt.Sprintf("Tool%d", i)})
	}
	f.showing(t)
	waitFor(t, "latest tool state", func() bool {
		calls := cardCalls(f, id)
		return len(calls) >= 2 && strings.Contains(calls[len(calls)-1].Message.Text, "Now: Tool29")
	})
	f.advance(t, c, 4)
	f.at(t, id, 4, "text", map[string]any{"text": "final answer", "final": true})
	f.at(t, id, 4, "turn_ended", map[string]any{"turn": 1, "by": "agent", "outcome": "completion", "background": 0})
	// Ordinary text is not blocked by the card's five-second edit gate.
	f.postedUntil(t, id, "final answer")
	f.advance(t, c, 5)
	waitFor(t, "finished status", func() bool {
		calls := cardCalls(f, id)
		return len(calls) > 0 && strings.HasPrefix(calls[len(calls)-1].Message.Text, "done · 30 steps · ")
	})
	calls := cardCalls(f, id)
	if len(calls) > 3 {
		t.Fatalf("%d edits for thirty events", len(calls)-1)
	}
	last := calls[len(calls)-1].Message
	if strings.Contains(last.Text, "\n") || len(last.Choices) != 0 || !last.Quiet {
		t.Fatalf("finished card: %+v", last)
	}
	f.advance(t, c, 100)
	settle()
	for _, call := range f.driver.Calls(f.conv(id)) {
		if strings.Contains(call.Message.Text, "Still working") {
			t.Fatal("old quiet-gap line was posted")
		}
	}
}

func TestStatusCardOutcomes(t *testing.T) {
	for _, tc := range []struct{ outcome, reason, want string }{{"completion", "", "done"}, {"failure", "crashed", "failed"}, {"failure", "interrupted", "stopped"}, {"failure", "stopped", "stopped"}, {"blocked", "", "waiting for an answer"}} {
		r := &reader{quiet: map[control.ThreadID]*quiet{}, conv: func(control.ThreadID) surface.Conversation { return chanConv }}
		r.track(control.Event{Thread: 1, Pos: 1, Kind: "turn_started", Time: t0})
		raw, _ := json.Marshal(map[string]string{"outcome": tc.outcome, "reason": tc.reason})
		rows := r.track(control.Event{Thread: 1, Pos: 2, Kind: "turn_ended", Time: t0.Add(7 * time.Second), Data: raw})
		if len(rows) != 1 || rows[0].Message.Text != tc.want+" · 0 steps · 0m 07s" || len(rows[0].Message.Choices) != 0 {
			t.Fatalf("%s/%s: %+v", tc.outcome, tc.reason, rows)
		}
	}
}

type heldCardEdit struct {
	*fake.Driver
	entered, release chan struct{}
	once             sync.Once
}

func (d *heldCardEdit) Edit(ctx context.Context, ref surface.MessageRef, m surface.Message) error {
	d.once.Do(func() { close(d.entered) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.release:
	}
	return d.Driver.Edit(ctx, ref, m)
}

func TestSlowCardNeverBlocksProgressOrFinalText(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	d := &heldCardEdit{Driver: f.driver, entered: make(chan struct{}), release: make(chan struct{})}
	f.fe.Driver = d
	f.fe.Outbox.Driver = d
	stop := f.showing(t)
	waitFor(t, "card post", func() bool { return len(cardCalls(f, id)) > 0 })
	f.event(t, id, "tool_started", map[string]any{"id": "one", "tool": "Bash", "activity": "arguments: {\"command\":\"go test ./...\"}"})
	select {
	case <-d.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no card edit")
	}
	f.event(t, id, "text", map[string]any{"text": "progress while editing", "final": false})
	f.postedUntil(t, id, "progress while editing")
	f.event(t, id, "text", map[string]any{"text": "answer while editing", "final": true})
	f.postedUntil(t, id, "answer while editing")
	close(d.release)
	stop()
}

type cardLimited struct{ delay time.Duration }

func (e cardLimited) Error() string             { return "rate limited" }
func (e cardLimited) RetryAfter() time.Duration { return e.delay }

func TestRateLimitedCardRetainsLatestStateAcrossRestart(t *testing.T) {
	c := &clock{t: t0}
	f := newFront(t, workspaces{}, withClock(c))
	id := f.runningThread(t)
	stop := f.showing(t)
	waitFor(t, "card", func() bool { return len(cardCalls(f, id)) == 1 })
	f.driver.Fail(fake.OpEdit, 1, cardLimited{5 * time.Second})
	f.at(t, id, 0, "tool_started", map[string]any{"id": "old", "tool": "Old"})
	waitFor(t, "persisted card cooldown", func() bool {
		var n int
		f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE json_extract(message,'$.retry_at')>0`).Scan(&n)
		return n > 0
	})
	f.at(t, id, 1, "tool_started", map[string]any{"id": "new", "tool": "Latest"})
	f.advance(t, c, 1)
	waitFor(t, "durable newest render before restart", func() bool {
		var n int
		f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE state='pending' AND json_extract(message,'$.text') LIKE '%Now: Latest%'`).Scan(&n)
		return n > 0
	})
	stop()
	f.showing(t)
	f.advance(t, c, 5)
	waitFor(t, "newest render after retry", func() bool {
		calls := cardCalls(f, id)
		return len(calls) > 1 && strings.Contains(calls[len(calls)-1].Message.Text, "Now: Latest")
	})
	for _, call := range cardCalls(f, id)[1:] {
		if strings.Contains(call.Message.Text, "Now: Old") {
			t.Fatal("retried superseded tool state")
		}
	}
}

func TestInitialCardSurvivesTransientFailuresWithoutBacklog(t *testing.T) {
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	// Ensure the ordinary prompt has been delivered before injecting failures.
	f.postedUntil(t, id, "the prompt")
	f.driver.Fail(fake.OpPost, 4, fmt.Errorf("temporary failure"))
	f.at(t, id, 0, "turn_started", map[string]any{"turn": 1, "by": "agent"})
	f.showing(t)
	waitFor(t, "card after more than MaxFailures", func() bool { return len(cardCalls(f, id)) > 0 })
}

func TestCardPresentationIsBounded(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	q := &quiet{since: t0, plan: strings.Repeat("x", 1200), tools: []tool{{name: "Tool", summary: strings.Repeat("x", 8000), since: t0}}}
	if text := f.fe.cardMessage(context.Background(), id, q, t0).Text; len(text) > 1900 {
		t.Fatalf("oversized card: %d bytes", len(text))
	}
}

func TestCardLinksOnlyAConfiguredDashboard(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	q := &quiet{since: t0}
	for _, base := range []string{"", "https://user:secret@dash.example.com", "https://dash.example.com/?token=secret", "https://dash.example.com/#secret", "https://dash.example.com/private"} {
		f.fe.DashboardURL = base
		m := f.fe.cardMessage(context.Background(), id, q, t0)
		if len(m.Links) != 0 || strings.Contains(m.Text, "Live terminal") {
			t.Fatalf("invalid or unconfigured base produced navigation: %+v", m)
		}
	}
	for _, base := range []string{"https://dash.example.com/", "http://localhost:1234"} {
		f.fe.DashboardURL = base
		m := f.fe.cardMessage(context.Background(), id, q, t0)
		want := surface.Link{Label: "Live terminal", URL: fmt.Sprintf("%s/?thread=%d", strings.TrimRight(base, "/"), id)}
		if len(m.Links) != 1 || m.Links[0] != want || strings.Contains(m.Text, "[Live terminal]") {
			t.Fatalf("missing structured terminal link %+v: %+v", want, m)
		}
	}
}

func TestStatusCardDeliversStructuredTerminalLink(t *testing.T) {
	f := newFront(t, workspaces{})
	f.fe.DashboardURL = "https://dash.example.com"
	id := f.runningThread(t)
	f.showing(t)
	waitFor(t, "the delivered terminal link", func() bool {
		for _, c := range cardCalls(f, id) {
			if strings.Contains(c.Message.Text, fmt.Sprintf("https://dash.example.com/?thread=%d", id)) {
				return true
			}
		}
		return false
	})
}

// A turn that completes with one of the agent's questions still open waits
// for its answer: the card ends as the lamp and the ping do (#2547). Once
// the question was answered, the completed turn is done.
func TestStatusCardCompletionWithOpenQuestion(t *testing.T) {
	for _, tc := range []struct {
		name     string
		answered bool
		want     string
	}{{"open", false, "waiting for an answer · 1 steps · "}, {"answered", true, "done · 1 steps · "}} {
		t.Run(tc.name, func(t *testing.T) {
			c := &clock{t: t0}
			f := newFront(t, workspaces{}, withClock(c))
			id, _ := f.started(t)
			f.at(t, id, 0, "turn_started", map[string]any{"turn": 1, "by": "agent"})
			f.at(t, id, 0, "tool_started", map[string]any{"id": "ask", "tool": "AskUserQuestion"})
			f.at(t, id, 1, "request", map[string]any{"request": "1:q1", "approval": false, "text": "Which colour?", "choices": []string{"red", "blue"}})
			if tc.answered {
				f.at(t, id, 2, "answer", map[string]any{"turn": 1, "request": "1:q1", "text": "red"})
			}
			f.at(t, id, 2, "tool_ended", map[string]any{"id": "ask", "tool": "AskUserQuestion"})
			f.at(t, id, 3, "turn_ended", map[string]any{"turn": 1, "by": "agent", "outcome": "completion", "background": 0})
			f.showing(t)
			f.advance(t, c, 5)
			waitFor(t, "finished status", func() bool {
				calls := cardCalls(f, id)
				return len(calls) > 1 && !strings.Contains(calls[len(calls)-1].Message.Text, "\n")
			})
			calls := cardCalls(f, id)
			if last := calls[len(calls)-1].Message.Text; !strings.HasPrefix(last, tc.want) {
				t.Fatalf("card ends %q, want prefix %q", last, tc.want)
			}
		})
	}
}
