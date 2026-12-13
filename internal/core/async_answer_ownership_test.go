package core

import (
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func asyncAnswerFixture1111(t *testing.T, mode string) (*fixture, int64, int64) {
	t.Helper()
	f := newFixture(t, fakeOwner{})
	_, sid := f.running(t, "answer")
	var original int64
	if err := f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&original); err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q", NonBlocking: mode != "blocking"}})
	if mode == "completed" {
		f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded})
	}
	return f, sid, original
}

func TestAsyncAnswerOwnershipPrepared1111(t *testing.T) {
	for _, mode := range []string{"running", "completed", "blocking"} {
		t.Run(mode, func(t *testing.T) {
			f, sid, original := asyncAnswerFixture1111(t, mode)
			var pending int64
			answer := control.Answer{Text: "fixture answer"}
			err := f.core.Store.Update(t.Context(), func(tx *store.Tx) error {
				var err error
				pending, err = f.core.pendQuestionAnswer(t.Context(), tx, sid, session.Input{
					Kind: session.Answer, Request: "q", Principal: "owner", Text: answer.Text, Key: "answer:q",
				}, answer)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			var owned, current int64
			if err := f.core.Store.DB.QueryRow(`SELECT caller_turn FROM pending_inputs WHERE id = ? AND session_id = ?`, pending, sid).Scan(&owned); err != nil {
				t.Fatal(err)
			}
			if err := f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&current); err != nil {
				t.Fatal(err)
			}
			if mode == "running" {
				if owned != 0 || current != original {
					t.Fatalf("joining answer acquired continuing work: owned=%d current=%d original=%d", owned, current, original)
				}
			} else if owned == 0 || owned != current || current == original {
				t.Fatalf("new answering turn lost delivery ownership: owned=%d current=%d original=%d", owned, current, original)
			}
			before := count(t, f.core.Store, "pending_inputs")
			err = f.core.Store.Update(t.Context(), func(tx *store.Tx) error {
				_, err := f.core.pendQuestionAnswer(t.Context(), tx, sid, session.Input{Kind: session.Answer, Request: "q"}, answer)
				return err
			})
			if !errors.Is(err, session.ErrRefused) || count(t, f.core.Store, "pending_inputs") != before {
				t.Fatalf("duplicate answer was retained: %v", err)
			}
		})
	}
}

func TestAsyncAnswerOwnershipRollbackPrepared1111(t *testing.T) {
	f, sid, original := asyncAnswerFixture1111(t, "running")
	beforeEvents := count(t, f.core.Store, "events")
	beforePending := count(t, f.core.Store, "pending_inputs")
	injected := errors.New("fixture: later authority recording failed")
	err := f.core.Store.Update(t.Context(), func(tx *store.Tx) error {
		if _, err := f.core.pendQuestionAnswer(t.Context(), tx, sid, session.Input{Kind: session.Answer, Request: "q", Principal: "owner"}, control.Answer{Text: "answer"}); err != nil {
			return err
		}
		return injected
	})
	if !errors.Is(err, injected) {
		t.Fatal(err)
	}
	var state string
	var current int64
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM requests WHERE session_id = ? AND request = 'q'`, sid).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if state != session.RequestOpen || current != original || count(t, f.core.Store, "events") != beforeEvents || count(t, f.core.Store, "pending_inputs") != beforePending {
		t.Fatal("failed answer transaction consumed the request, changed its turn or retained partial input/events")
	}
	for _, in := range []session.Input{{Kind: session.Send, Request: "q"}, {Kind: session.Answer}, {Kind: session.Answer, Request: "missing"}} {
		err := f.core.Store.Update(t.Context(), func(tx *store.Tx) error {
			_, err := f.core.pendQuestionAnswer(t.Context(), tx, sid, in, control.Answer{Text: "answer"})
			return err
		})
		if !errors.Is(err, session.ErrRefused) || count(t, f.core.Store, "events") != beforeEvents || count(t, f.core.Store, "pending_inputs") != beforePending {
			t.Fatalf("invalid answer changed durable state: input=%+v err=%v", in, err)
		}
	}
}

func TestAsyncAnswerWrongSessionPrepared1111(t *testing.T) {
	f, sid, original := asyncAnswerFixture1111(t, "running")
	_, other := f.running(t, "other-session")
	beforeEvents := count(t, f.core.Store, "events")
	beforePending := count(t, f.core.Store, "pending_inputs")
	err := f.core.Store.Update(t.Context(), func(tx *store.Tx) error {
		_, err := f.core.pendQuestionAnswer(t.Context(), tx, other, session.Input{Kind: session.Answer, Request: "q", Principal: "owner"}, control.Answer{Text: "wrong session"})
		return err
	})
	if !errors.Is(err, session.ErrRefused) || count(t, f.core.Store, "events") != beforeEvents || count(t, f.core.Store, "pending_inputs") != beforePending {
		t.Fatalf("another session's answer was retained: %v", err)
	}
	var requestState string
	var current int64
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM requests WHERE session_id=? AND request='q'`, sid).Scan(&requestState); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id=? AND ended_at IS NULL`, sid).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if requestState != session.RequestOpen || current != original {
		t.Fatal("another session's refused answer changed the original question/turn")
	}
}

// Until the existing Answer callsite uses the prepared helper, this public
// regression must fail for a joining answer. Blocking/finished-turn answers
// retain their own newly created turn and are controls, not waived assertions.
func TestAsyncAnswerOwnershipIntegration1111(t *testing.T) {
	for _, mode := range []string{"running", "completed", "blocking"} {
		t.Run(mode, func(t *testing.T) {
			f, sid, original := asyncAnswerFixture1111(t, mode)
			if err := f.owner.Answer(t.Context(), session.RequestHandle(sid, "q"), control.Answer{Text: "answer"}); err != nil {
				t.Fatal(err)
			}
			var owned int64
			if err := f.core.Store.DB.QueryRow(`SELECT caller_turn FROM pending_inputs WHERE session_id = ? AND request = 'q'`, sid).Scan(&owned); err != nil {
				t.Fatal(err)
			}
			if mode == "running" && owned != 0 {
				t.Errorf("public Answer owns pre-existing turn %d (original %d); delivery rejection would end unrelated work", owned, original)
			}
			if mode != "running" && (owned == 0 || owned == original) {
				t.Errorf("new answering turn not owned: owned=%d original=%d", owned, original)
			}
		})
	}
}
