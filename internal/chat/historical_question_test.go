package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Exercise the real front end and admission API with absent policy keys.
func TestHistoricalQuestionReplyKeepsDefaultFollowUp(t *testing.T) {
	for _, place := range []string{"opened", "own", "existing", "failed"} {
		for _, ended := range []string{"answered", "withdrawn"} {
			t.Run(place+"/"+ended, func(t *testing.T) {
				f := conversationsFront(t)
				conv := surface.Conversation{Channel: channel, Thread: "existing"}
				seed := conv
				if place == "opened" || place == "own" {
					seed = chanConv
				}
				if err := f.fe.handle(callMessage(seed, "start", fake.Person(owner), "hello")); err != nil {
					t.Fatal(err)
				}
				l := f.runner.all()[0]
				if seed == chanConv {
					conv = f.threads()[0].Opened
				}
				if place == "own" {
					f.setKind(t, l.Thread, control.KindSupervisor)
				}
				apply := func(e agent.Event) {
					t.Helper()
					if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
				apply(agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "chat"})
				if err := f.fe.handle(callMessage(conv, "prime", fake.Person(owner), "prime")); err != nil {
					t.Fatal(err)
				}
				apply(agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "sender question?"}})
				f.showing(t)
				q := postedSenderQuestion(t, f, conv)
				if ended == "answered" {
					in := callMessage(conv, "answer", fake.Person(owner), "blue")
					in.ReplyTo = &q
					if err := f.fe.handle(in); err != nil {
						t.Fatal(err)
					}
				} else {
					apply(agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
				}
				if place == "failed" {
					// A previously running conversation can fail on a later wake.
					apply(agent.Event{Seq: 4, Kind: agent.TurnEnded, Status: agent.Completed})
					for _, in := range []session.Input{{Kind: session.IdleTimeout}, {Kind: session.Wake}} {
						if err := f.core.Machine.Apply(t.Context(), l.Session, in); err != nil {
							t.Fatal(err)
						}
					}
					apply(agent.Event{Seq: 5, Kind: agent.SessionEnded, Reason: agent.BlockedAtStart})
				}
				in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: "later"}, Author: fake.Person(owner), Text: "one more thing", ReplyTo: &q}
				in.Call = place == "existing" || place == "failed"
				before := len(f.runner.handed())
				for i := 0; i < 2; i++ {
					if err := f.fe.handle(in); err != nil {
						t.Fatal(err)
					}
				}
				if place == "failed" {
					got := f.runner.all()
					if len(got) != 2 || got[1].Thread != l.Thread || got[1].Session == l.Session || got[1].Input.Text != in.Text {
						t.Fatalf("historical reply did not retry once: %+v", got)
					}
				} else {
					got := f.runner.handed()
					if len(got) != before+1 || got[len(got)-1] != "deliver one more thing" {
						t.Fatalf("historical reply lost or duplicated: %v", got)
					}
				}
			})
		}
	}
}

type historicalQuestionGate struct{ change func() }

func (g *historicalQuestionGate) Run(_ context.Context, c control.HookCall) control.HookResult {
	if c.Point == "before_agent_run" && g.change != nil {
		change := g.change
		g.change = nil
		change()
	}
	return control.HookResult{Text: c.Text}
}

func TestHistoricalQuestionReplyCannotAnswerReplacement(t *testing.T) {
	for _, when := range []string{"before-lookup", "privacy-check", "input-hook"} {
		t.Run(when, func(t *testing.T) {
			f, l, conv, q, _ := questionSenderFixture(t)
			apply := func(e agent.Event) {
				t.Helper()
				if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
					t.Fatal(err)
				}
			}
			apply(agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
			replace := func() {
				apply(agent.Event{Seq: 4, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q2", Text: "replacement?"}})
			}
			switch when {
			case "before-lookup":
				replace()
			case "privacy-check":
				f.fe.Driver = &questionRaceDriver{Driver: f.driver, change: replace}
			case "input-hook":
				f.core.Hooks = &historicalQuestionGate{change: replace}
			}
			in := callMessage(conv, "later", fake.Person(owner), "old question follow-up")
			in.ReplyTo = &q
			for i := 0; i < 2; i++ {
				if err := f.fe.handle(in); err != nil {
					t.Fatal(err)
				}
			}
			if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime" {
				t.Fatalf("retargeted historical reply: %s", got)
			}
			waitFor(t, "one refusal", func() bool {
				n := 0
				for _, c := range f.driver.Calls(conv) {
					if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "nothing was sent") {
						n++
					}
				}
				if n > 1 {
					t.Fatalf("duplicate refusal: %d", n)
				}
				return n == 1
			})
			var state string
			if err := f.core.Store.DB.QueryRow(`SELECT state FROM requests WHERE request='q2'`).Scan(&state); err != nil || state != "open" {
				t.Fatalf("replacement state=%s: %v", state, err)
			}
		})
	}
}

func TestHistoricalQuestionReplyAloneDoesNotBypassMention(t *testing.T) {
	f, l, conv, q, _ := questionSenderFixture(t)
	if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}}}); err != nil {
		t.Fatal(err)
	}
	in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: "plain-old-reply"}, Author: fake.Person(owner), Text: "not a call", ReplyTo: &q}
	if err := f.fe.handle(in); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime" {
		t.Fatalf("bypassed mention: %s", got)
	}
	waitFor(t, "stale question refusal", func() bool {
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "nothing was sent") {
				return true
			}
		}
		return false
	})
}

func TestHistoricalQuestionReplyRedeliveryStaysBound(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		name := "accepted"
		if rejected {
			name = "hook-rejected"
		}
		t.Run(name, func(t *testing.T) {
			f, _, conv, q, _ := questionSenderFixture(t)
			first := callMessage(conv, "first-answer", fake.Person(owner), "blue")
			first.ReplyTo = &q
			gate := &questionInputGate{blocked: rejected}
			f.core.Hooks = gate
			if err := f.fe.handle(first); err != nil {
				t.Fatal(err)
			}
			if rejected {
				gate.blocked = false
				other := callMessage(conv, "other-answer", fake.Person(owner), "green")
				other.ReplyTo = &q
				if err := f.fe.handle(other); err != nil {
					t.Fatal(err)
				}
			}
			before := strings.Join(f.runner.handed(), ";")
			// Repeated deliveries must never reinterpret an attempted answer as a new input.
			for i := 0; i < 2; i++ {
				if err := f.fe.handle(first); err != nil {
					t.Fatal(err)
				}
			}
			if got := strings.Join(f.runner.handed(), ";"); got != before {
				t.Fatalf("redelivered answer became ordinary input: %s -> %s", before, got)
			}
		})
	}
}

// A reply to an old question post is ordinary input, so it takes the same
// route as any other input when no question is open: a wake's conversation
// that runs makes it wait and retry, and a usage limit's stop holds it for the
// next wake. Neither is the refusal for a different waiting question.
func TestHistoricalQuestionReplyKeepsWakeAndLimitRoutes(t *testing.T) {
	for _, tc := range []string{"wake-running", "usage-limit"} {
		t.Run(tc, func(t *testing.T) {
			f, l, conv, q, _ := questionSenderFixture(t)
			if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}}}); err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "wake-running":
				if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET set_aside = 'conversation' WHERE id = ?`, l.Session); err != nil {
					t.Fatal(err)
				}
			case "usage-limit":
				if _, err := f.core.Store.DB.Exec(`INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES (?, ?, 1, 9999999999999, 1, 1)`, channel, int64(l.Thread)); err != nil {
					t.Fatal(err)
				}
			}
			in := callMessage(conv, "later", fake.Person(owner), "one more thing")
			in.ReplyTo = &q
			err := f.fe.handle(in)
			switch tc {
			case "wake-running":
				// The error keeps the retry and the cursor, as for any input.
				if !errors.Is(err, control.ErrWakeRunning) {
					t.Fatalf("wake running: err=%v, want ErrWakeRunning", err)
				}
			case "usage-limit":
				if err != nil {
					t.Fatal(err)
				}
				var held int
				if e := f.core.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_held`).Scan(&held); e != nil || held != 1 {
					t.Fatalf("held=%d err=%v, want the reply kept for the next wake", held, e)
				}
			}
			if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime" {
				t.Fatalf("delivered into the running thread: %s", got)
			}
			for _, c := range f.driver.Calls(conv) {
				if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "nothing was sent") {
					t.Fatalf("a refusal for a question that is not waiting: %q", c.Message.Text)
				}
			}
		})
	}
}
