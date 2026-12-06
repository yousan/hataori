package chat

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type refusedButtonStop struct{ *starts }

func (refusedButtonStop) Interrupt(context.Context, int64, int64, session.Stopper) error {
	return fmt.Errorf("the window is in copy mode: %w", control.ErrNotInterrupted)
}

func TestARefusedStopButtonAnswersItsPresser(t *testing.T) {
	for _, bothQueued := range []bool{true, false} {
		t.Run(fmt.Sprintf("both_queued=%v", bothQueued), func(t *testing.T) {
			for _, presser := range []string{owner, hook} {
				t.Run(presser, func(t *testing.T) {
					f, release := held1095Front(t)
					id := f.runningThread(t)
					ctx, conv := context.Background(), f.conv(id)
					if !bothQueued {
						initial := pending1095(t, f, conv, 1)
						release()
						wait1095Sent(t, f, initial)
						release = hold1095Idle(t, f, conv)
					}
					f.core.Runner = refusedButtonStop{f.runner}
					var turn uint64
					if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT pos FROM events WHERE thread_id = ? AND kind = 'turn_started' ORDER BY pos DESC LIMIT 1`, int64(id)).Scan(&turn); err != nil {
						t.Fatal(err)
					}
					token := stopChoice(id, turn).Token
					press := surface.Selection{Ref: surface.MessageRef{Conv: conv, ID: "line-1"}, Author: fake.Person(presser), Token: token, Tokens: []string{token}}
					f.fe.Choice(press)
					f.fe.Choice(press)
					wantPending := 1
					if bothQueued {
						wantPending = 2
						if calls := posts1095(f, conv); len(calls) != 0 {
							t.Fatalf("held sender already posted: %+v", calls)
						}
					}
					pending := pending1095(t, f, conv, wantPending)
					release()
					wait1095Sent(t, f, pending)
					calls := posts1095(f, conv)
					t.Logf("delivered posts: %s", texts(calls))
					want := refused1095Text + "|the prompt"
					if !bothQueued {
						want = "the prompt|" + refused1095Text
					}
					if got := texts(calls); got != want {
						t.Fatalf("controlled delivery order %q, want %q", got, want)
					}
					// Match the delivered refusal itself; a later prompt does not
					// make a successfully delivered refusal disappear (#1095).
					m := refusal1095(t, calls).Message
					if m.ReplyTo == nil || *m.ReplyTo != press.Ref || len(m.Notify) != 1 || m.Notify[0] != presser || m.Quiet {
						t.Fatalf("refusal did not answer and notify only its presser: %+v", m)
					}
					if stopped, err := f.fe.stopped(ctx, id, turn); err != nil || stopped {
						t.Fatalf("refused Stop recorded as accepted: %v, %v", stopped, err)
					}
					var state string
					if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil || state != "running" {
						t.Fatalf("refused Stop changed session state: %q, %v", state, err)
					}
					q := &quiet{anchor: turn, turn: turn, since: time.Unix(0, 0)}
					rows := f.fe.lineRows(ctx, &reader{conv: f.conv}, q.since.Add(f.fe.quietAfter()), id, q)
					if len(rows) != 1 || len(rows[0].Message.Choices) != 1 || rows[0].Message.Choices[0] != stopChoice(id, turn) {
						t.Fatalf("refused Stop no longer offers its button: %+v", rows)
					}
					// Replay after confirmed delivery, too: the durable refusal key
					// must not enqueue or deliver a second notice.
					f.fe.Choice(press)
					pending1095(t, f, conv, 0)
					refusal1095(t, posts1095(f, conv))
					// The same button still works when a later interrupt is accepted.
					f.core.Runner = f.runner
					f.fe.Choice(press)
					f.runner.mu.Lock()
					stops := f.runner.stops
					f.runner.mu.Unlock()
					if stopped, err := f.fe.stopped(ctx, id, turn); err != nil || !stopped || stops != 1 {
						t.Fatalf("retry did not accept the still-active Stop: %v, %v, interrupts=%d", stopped, err, stops)
					}
				})
			}
		})
	}
}

// A delayed handoff remains in a running turn, and replaying its durable
// event after reconnect does not post the notice again.
func TestAnOwedEnterIsShownInTheThreadOnce(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	f.showing(t)
	in := session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.InputWaiting, Input: "waiting", Reason: "Enter could not be handed to the agent's window"}}
	for range 2 {
		if err := f.core.Machine.Apply(context.Background(), 1, in); err != nil {
			t.Fatal(err)
		}
	}
	text := "The message is waiting: Enter could not be handed to the agent's window."
	calls := f.postedUntil(t, id, text)
	n := 0
	for _, call := range calls {
		if call.Message.Text == text {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d waiting notices, want one", n)
	}
	var state string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil || state != "running" {
		t.Fatalf("waiting state %q, %v", state, err)
	}
}
