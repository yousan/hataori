package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

type cannotCheckLinks struct{ control.ScopeOwner }

type retryWorkspaces struct {
	confinedWorkspaces
	calls int
	err   error
}

func (w *retryWorkspaces) Confined(ctx context.Context, id control.ThreadID, dir string) (string, error) {
	w.calls++
	if w.err != nil {
		return "", w.err
	}
	return w.confinedWorkspaces.Confined(ctx, id, dir)
}

func TestConversationRetryPreparesWorkspace(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprint("refused=", refused), func(t *testing.T) {
			k := newKinds(t)
			er := &earlierRunner{fakeRunner: k.runner}
			k.core.Runner = er
			unavailable := errors.New("workspace unavailable")
			w := &retryWorkspaces{err: unavailable}
			k.core.Workspaces = w
			id, err := k.try(control.KindConversation, "failed-preparation")
			if id == 0 || !errors.Is(err, unavailable) || k.threadState(t, id) != control.Failed || len(er.launches) != 0 {
				t.Fatalf("initial preparation: thread %d, error %v, launches %d", id, err, len(er.launches))
			}
			if !refused {
				w.err = nil
			}
			ctx := context.Background()
			caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
			err = k.core.RetryConversation(ctx, caller, id, "retry-preparation", control.Input{Text: "continue"})
			if w.calls != 2 {
				t.Fatalf("workspace preparations: %d, want 2", w.calls)
			}
			if refused {
				if !errors.Is(err, unavailable) || k.threadState(t, id) != control.Failed || len(er.launches) != 0 {
					t.Fatalf("refused retry: error %v, launches %d", err, len(er.launches))
				}
				return
			}
			if err != nil || len(er.launches) != 1 {
				t.Fatalf("prepared retry: error %v, launches %d", err, len(er.launches))
			}
			last := er.launches[0]
			if last.Dir != k.dir || !last.Confined || last.Input.Text != "continue" {
				t.Fatalf("launch: %+v", last)
			}
			var dir, raw string
			if err := k.core.Store.DB.QueryRow(`SELECT workspace FROM threads WHERE id = ?`, int64(id)).Scan(&dir); err != nil {
				t.Fatal(err)
			}
			if err := k.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id = ?`, last.Session).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var first FirstInput
			if err := json.Unmarshal([]byte(raw), &first); err != nil {
				t.Fatal(err)
			}
			if dir != k.dir || first.Dir != k.dir || first.Text != "continue" {
				t.Fatalf("recorded workspace %q, input %+v", dir, first)
			}
		})
	}
}

func TestConfinedLinksRequireClientPrivacyCheck(t *testing.T) {
	k := newKinds(t)
	id := k.start(t, control.KindConversation, "public")
	k.core.Owners["chat"] = cannotCheckLinks{fakeOwner{key: "opened"}}
	ctx := context.Background()
	before := len(links(t, k.fixture, id))
	if _, err := k.owner.Link(ctx, id, control.LinkRef{Client: "chat", Channel: "s", Thread: "unknown"}); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("Link: %v", err)
	}
	if got := len(links(t, k.fixture, id)); got != before {
		t.Fatalf("links: %d, want %d", got, before)
	}
	if got, err := k.try(control.KindConversation, "unknown-start"); !errors.Is(err, control.ErrForbidden) || got != 0 {
		t.Fatalf("start: %d, %v", got, err)
	}
	// A conversation the client opens itself remains supported even when
	// the client cannot inspect the privacy of existing conversations.
	if got, err := k.core.StartConfined(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all},
		control.StartRequest{Scope: "s", Key: "opened", Input: control.Input{Text: "hello"}}, control.KindConversation, InDir(k.dir)); err != nil || got == 0 {
		t.Fatalf("opened: %d, %v", got, err)
	}
}

func TestConversationRetryKeepsFailedResumeContext(t *testing.T) {
	for _, tc := range []struct{ queued, inputless bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("queued=%t/inputless=%t", tc.queued, tc.inputless), func(t *testing.T) {
			queued := tc.queued
			k := newKinds(t)
			sc := k.core.Scopes["s"]
			sc.ConversationsAtOnce = 1
			k.core.Scopes["s"] = sc
			er := &earlierRunner{fakeRunner: k.runner}
			k.core.Runner = er
			id := k.start(t, control.KindConversation, "resuming")
			ctx := context.Background()
			sid, _, err := k.core.current(ctx, k.core.Store.DB, id)
			if err != nil {
				t.Fatal(err)
			}
			// As a wake records it before the runner attempts to resume the agent.
			if _, err := k.core.Store.DB.Exec(`UPDATE sessions SET state = 'creating', first_input = json_set(first_input, '$.wake', json('true'), '$.no_input', json(?)) WHERE id = ?`, fmt.Sprint(tc.inputless), sid); err != nil {
				t.Fatal(err)
			}
			if _, err := k.core.Store.DB.Exec(`UPDATE threads SET state = 'creating' WHERE id = ?`, int64(id)); err != nil {
				t.Fatal(err)
			}
			if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "resume: conversation unavailable"}); err != nil {
				t.Fatal(err)
			}
			var blocker control.ThreadID
			if queued {
				blocker = k.start(t, control.KindConversation, "blocker")
				if err := k.owner.Send(ctx, blocker, "busy", control.Input{Text: "busy"}, control.Deliver); err != nil {
					t.Fatal(err)
				}
			}
			before := len(er.launches)
			if err := k.core.RetryConversation(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}, id, "next-call", control.Input{Text: "continue"}); err != nil {
				t.Fatal(err)
			}
			if queued {
				if len(er.launches) != before {
					t.Fatal("retry did not wait for a place")
				}
				var n int
				if err := k.core.Store.DB.QueryRow(`SELECT count(*) FROM waiting_inputs WHERE thread_id = ?`, int64(id)).Scan(&n); err != nil || n != 1 {
					t.Fatalf("retry queue: %d inputs, error %v", n, err)
				}
				bs, _, err := k.core.current(ctx, k.core.Store.DB, blocker)
				if err != nil {
					t.Fatal(err)
				}
				k.agentEvent(t, bs, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
				next, hand, err := k.core.giveNext(ctx, "s", nil)
				if err != nil || next != id || hand == nil {
					t.Fatalf("waiting retry: %d, %v", next, err)
				}
				if err := hand(); err != nil {
					t.Fatal(err)
				}
			}
			last := er.launches[len(er.launches)-1]
			if last.Context == "" || last.Input.Text != "continue" || last.NoInput || last.AcceptedOperation != control.OpStart {
				t.Fatalf("retry: %+v", last)
			}
			var raw string
			if err := k.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id = ?`, last.Session).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var first FirstInput
			if err := json.Unmarshal([]byte(raw), &first); err != nil {
				t.Fatal(err)
			}
			if first.Context != last.Context || first.Text != "continue" || first.NoInput || first.AcceptedOperation != control.OpStart {
				t.Fatalf("stored retry: %+v", first)
			}
		})
	}
}

// A new call replaces the failed first input, ahead of its follow-ups but
// behind other conversations already waiting, also after an inputless wake.
func TestConversationCallRetryKeepsQueueOrder(t *testing.T) {
	for _, occupied := range []bool{false, true} {
		for _, inputless := range []bool{false, true} {
			t.Run(fmt.Sprintf("occupied=%t/inputless=%t", occupied, inputless), func(t *testing.T) {
				k := newTalks(t, 1)
				r := &earlierRunner{fakeRunner: k.runner}
				k.core.Runner = r
				busy := k.runs(t, "busy")
				id := k.call(t, "retry")
				k.say(t, id, "follow-up")
				k.ends(t, busy)
				want(t, "initial admission", k.pass(t), "start retry")
				sid := k.session(t, id)
				if _, err := k.core.Store.DB.Exec(`UPDATE sessions SET first_input = json_set(first_input, '$.wake', json('true'), '$.no_input', json(?), '$.accepted_operation', ?) WHERE id = ?`, fmt.Sprint(inputless), int64(control.OpAttach), sid); err != nil {
					t.Fatal(err)
				}
				k.event(t, id, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: []string{"settings.json"}})
				busy = k.runs(t, "busy-again")
				older := k.call(t, "older")
				var row, pos int64
				if err := k.core.Store.DB.QueryRow(`SELECT id, pos FROM waiting_inputs WHERE thread_id = ?`, int64(older)).Scan(&row, &pos); err != nil {
					t.Fatal(err)
				}
				if !occupied {
					k.ends(t, busy)
				}
				ctx := context.Background()
				caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpStart}
				retry := func() {
					t.Helper()
					if err := k.core.RetryConversation(ctx, caller, id, "new-call", control.Input{Text: "new call"}); err != nil {
						t.Fatal(err)
					}
				}
				want(t, "retry waits", k.got(t, retry), "")
				var gotRow, gotPos int64
				if err := k.core.Store.DB.QueryRow(`SELECT id, pos FROM waiting_inputs WHERE thread_id = ?`, int64(older)).Scan(&gotRow, &gotPos); err != nil || gotRow != row || gotPos != pos {
					t.Fatalf("older queue entry changed: row %d/%d, pos %d/%d, error %v", gotRow, row, gotPos, pos, err)
				}
				var firstRow int64
				var raw string
				if err := k.core.Store.DB.QueryRow(`SELECT id, input FROM waiting_inputs WHERE thread_id = ? ORDER BY id LIMIT 1`, int64(id)).Scan(&firstRow, &raw); err != nil {
					t.Fatal(err)
				}
				var first FirstInput
				if err := json.Unmarshal([]byte(raw), &first); err != nil {
					t.Fatal(err)
				}
				if first.Key != "new-call" || first.Text != "new call" || first.Context == "" || first.NoInput || first.AcceptedOperation != control.OpStart {
					t.Fatalf("queued retry: %+v", first)
				}
				want(t, "duplicate retry", k.got(t, retry), "")
				var sameRow int64
				if err := k.core.Store.DB.QueryRow(`SELECT min(id) FROM waiting_inputs WHERE thread_id = ?`, int64(id)).Scan(&sameRow); err != nil || sameRow != firstRow || k.waits(t) != 3 {
					t.Fatalf("retry queue identity/count changed: row %d/%d, error %v", sameRow, firstRow, err)
				}
				if occupied {
					want(t, "no spare slot", k.pass(t), "")
					k.ends(t, busy)
				}
				want(t, "older waiter first", k.pass(t), "start older")
				k.ready(t, older)
				k.ends(t, older)
				want(t, "new call next", k.pass(t), "start new call")
				last := r.launches[len(r.launches)-1]
				if last.Thread != id || last.Context != first.Context || last.NoInput || last.AcceptedOperation != control.OpStart {
					t.Fatalf("retry launch: %+v", last)
				}
				k.ready(t, id)
				k.ends(t, id)
				want(t, "follow-up retained", k.pass(t), "deliver follow-up")
				want(t, "no old or duplicate call", k.pass(t), "")
			})
		}
	}
}
