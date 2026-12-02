package runner

import (
	"context"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
)

type deferredQuestionRunner struct {
	core.Runner
	launch  core.Launch
	pending int64
	request string
	answer  control.Answer
}

func (r *deferredQuestionRunner) Start(_ context.Context, l core.Launch) error {
	r.launch = l
	return nil
}
func (r *deferredQuestionRunner) Deliver(context.Context, int64, int64, control.Input) error {
	return nil
}
func (r *deferredQuestionRunner) Answer(_ context.Context, _ int64, pending int64, req string, a control.Answer) error {
	r.pending, r.request, r.answer = pending, req, a
	return nil
}

type typedAnswerCodec struct {
	agent.Codec
	answers []agent.Answer
}

func (c *typedAnswerCodec) Answer(a agent.Answer) (agent.Actions, error) {
	c.answers = append(c.answers, a)
	return agent.Actions{}, nil
}

// This fixture owns only a temporary store and fake codec; it starts no process.
func TestTypedQuestionOccurrenceIsCheckedBeforeCodecDispatch(t *testing.T) {
	for _, replay := range []bool{false, true} {
		for _, replacement := range []string{"none", "same handle", "other handle", "withdrawn"} {
			t.Run(fmt.Sprintf("replay=%t/%s", replay, replacement), func(t *testing.T) {
				st, c, r, err := build(t.TempDir(), options{}, &syncBuffer{})
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				paused := &deferredQuestionRunner{Runner: r}
				c.Runner = paused
				api := owner(c)
				id, err := api.Start(t.Context(), control.StartRequest{Scope: "s", Thread: "t", Key: "t", Input: control.Input{Text: "start"}})
				if err != nil {
					t.Fatal(err)
				}
				sid := paused.launch.Session
				apply := func(seq uint64, e agent.Event) {
					t.Helper()
					e.Seq = seq
					if err := c.Machine.Apply(t.Context(), sid, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
				apply(1, agent.Event{Kind: agent.SessionReady, SessionID: "fixture"})
				if err := api.Send(t.Context(), id, "prime", control.Input{Text: "prime"}, control.Deliver); err != nil {
					t.Fatal(err)
				}
				if _, err := st.DB.Exec(`DELETE FROM pending_inputs WHERE request=''`); err != nil {
					t.Fatal(err)
				} // fake runner acknowledged prime
				apply(2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "A?"}})
				req := session.RequestHandle(sid, "q1")
				var opening int64
				if err := st.DB.QueryRow(`SELECT max(pos) FROM events WHERE kind='request'`).Scan(&opening); err != nil {
					t.Fatal(err)
				}
				if err := api.(control.QuestionInputAnswerer).AnswerInput(t.Context(), req, opening, control.Input{Text: "only A"}); err != nil {
					t.Fatal(err)
				}
				codec := &typedAnswerCodec{}
				lv := &live{id: sid, codec: codec, upTo: paused.pending}
				r.live = map[int64]*live{sid: lv}
				replace := func() {
					if replacement != "none" {
						next := "q1"
						if replacement == "other handle" || replacement == "withdrawn" {
							next = "q2"
						}
						apply(3, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: next, Text: "B?"}})
						if replacement == "withdrawn" {
							apply(4, agent.Event{Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
						}
					}
				}
				if replay {
					replace()
					r.handOverPending(lv)
				} else {
					r.point = func(point string) {
						if point == "before pending dispatch" {
							replace()
						}
					}
					if err := r.Answer(t.Context(), sid, paused.pending, paused.request, paused.answer); err != nil {
						t.Fatal(err)
					}
				}
				want := 0
				if replacement == "none" || replacement == "other handle" {
					want = 1
				}
				if len(codec.answers) != want {
					t.Fatalf("codec received %d answers, want %d: %+v", len(codec.answers), want, codec.answers)
				}
				if want == 1 && (codec.answers[0].Request != "q1" || codec.answers[0].Text != "only A") {
					t.Fatalf("wrong question answered: %+v", codec.answers)
				}
				var remaining int
				if err := st.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=?`, paused.pending).Scan(&remaining); err != nil || remaining != 0 {
					t.Fatalf("pending=%d err=%v", remaining, err)
				}
				if replacement != "none" {
					var state string
					wantState := "waiting"
					if replacement == "withdrawn" {
						wantState = "running"
					}
					if err := st.DB.QueryRow(`SELECT state FROM threads WHERE id=?`, int64(id)).Scan(&state); err != nil || state != wantState {
						t.Fatalf("replacement question state=%s err=%v", state, err)
					}
				}
				if replacement == "other handle" || replacement == "withdrawn" {
					var state string
					if err := st.DB.QueryRow(`SELECT state FROM requests WHERE session_id=? AND request='q2'`, sid).Scan(&state); err != nil || state != "open" {
						t.Fatalf("unrelated question changed: state=%s err=%v", state, err)
					}
				}
			})
		}
	}
}
