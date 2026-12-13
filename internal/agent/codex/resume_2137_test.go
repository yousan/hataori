package codex

import (
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// The resume request asks for the thread without its turns, and a new
// thread's request does not (#2137).
func TestResumeExcludesTurns(t *testing.T) {
	lines := replay(t, "resume")
	id := send(t, lines, "thread/resume").Params["threadId"].(string)
	for _, confined := range []bool{false, true} {
		spec := agent.Spec{ResumeID: id}
		opts := Options{}
		if confined {
			spec.Confine = &agent.Confinement{}
			opts.confinedInstructions = "instructions"
		}
		a := NewCodec(spec, opts).Open()
		var resume *captured
		for _, w := range a.Write {
			if m := parse(t, w); m.Method == "thread/resume" {
				resume = &m
			}
		}
		if resume == nil || resume.Params["threadId"] != id || resume.Params["excludeTurns"] != true {
			t.Fatalf("confined=%v: resume request %+v", confined, resume)
		}
	}
	for _, w := range NewCodec(agent.Spec{}, Options{}).Open().Write {
		if m := parse(t, w); m.Method == "thread/start" {
			if _, ok := m.Params["excludeTurns"]; ok {
				t.Fatalf("new thread request: %+v", m.Params)
			}
		}
	}
}

// A resume answer without the thread's turns, as excludeTurns asks for,
// reports the thread and runs the input's turn as the captured answer with
// them does (TestResume). Synthetic: the captured answer with its turns taken
// out, or left empty.
func TestResumeAnswerWithoutTurns(t *testing.T) {
	lines := replay(t, "resume")
	id := send(t, lines, "thread/resume").Params["threadId"].(string)
	text := send(t, lines, "turn/start").Params["input"].([]any)[0].(map[string]any)["text"].(string)
	for _, empty := range []bool{false, true} {
		stripped, n := withoutTurns(t, lines, empty)
		if n != 1 {
			t.Fatalf("the capture's resume answer held %d turns; this test needs it to hold some", n)
		}
		c := NewCodec(agent.Spec{ResumeID: id}, Options{})
		c.Open()
		c.Input(agent.Input{ID: "in-r", Text: text})
		ev := clean(feed(t, c, stripped, 0))
		if len(ev) < 4 || ev[0].Kind != agent.SessionReady || ev[0].SessionID != id {
			t.Fatalf("empty=%v: %+v", empty, ev)
		}
		var started, ended bool
		finals := 0
		for _, e := range ev {
			started = started || (e.Kind == agent.TurnStarted && e.StartedBy == agent.ByCaller && e.Input == "in-r")
			if e.Kind == agent.Text && e.Final {
				finals++
			}
			ended = ended || (e.Kind == agent.TurnEnded && e.Status == agent.Completed)
		}
		if !started || finals != 1 || !ended {
			t.Fatalf("empty=%v: turn %+v", empty, ev)
		}
	}
}

// withoutTurns returns lines with the thread's turns, and the page of them,
// taken out of the answer to thread/resume, or left empty, and how many
// turns that answer held.
func withoutTurns(t *testing.T, lines []wireLine, empty bool) ([]wireLine, int) {
	t.Helper()
	resume := 0
	for _, l := range lines {
		var m message
		if l.Dir == "send" && json.Unmarshal(l.Msg, &m) == nil && m.Method == "thread/resume" {
			json.Unmarshal(m.ID, &resume)
		}
	}
	out := make([]wireLine, len(lines))
	copy(out, lines)
	held := -1
	for i, l := range out {
		var m map[string]any
		if l.Dir != "recv" || json.Unmarshal(l.Msg, &m) != nil || m["id"] != float64(resume) {
			continue
		}
		r, _ := m["result"].(map[string]any)
		th, _ := r["thread"].(map[string]any)
		if th == nil {
			continue
		}
		turns, _ := th["turns"].([]any)
		held = len(turns)
		if empty {
			th["turns"] = []any{}
		} else {
			delete(th, "turns")
			delete(r, "initialTurnsPage")
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		out[i].Msg = b
	}
	return out, held
}

// A line too long to read, while the answer to thread/resume is still to
// come, ends the session as one that cannot be resumed; at any other point
// the codec says nothing of it (#2137).
func TestLineTooLongDuringResume(t *testing.T) {
	lines := replay(t, "resume")
	id := send(t, lines, "thread/resume").Params["threadId"].(string)
	var initialize, ready []wireLine // up to the answer to initialize; up to the thread's
	for i, l := range lines {
		var m message
		if l.Dir != "recv" || json.Unmarshal(l.Msg, &m) != nil || len(m.ID) == 0 {
			continue
		}
		var n int
		json.Unmarshal(m.ID, &n)
		if n == 1 && initialize == nil {
			initialize = lines[:i+1]
		}
		if n == 2 && ready == nil {
			ready = lines[:i+1]
		}
	}
	if initialize == nil || ready == nil {
		t.Fatal("capture without the answers")
	}
	cannotResume := func(t *testing.T, c agent.Codec) {
		t.Helper()
		a := c.(agent.LineTooLong).LineTooLong()
		if len(a.Events) != 1 || a.Events[0].Kind != agent.SessionEnded || a.Events[0].Reason != agent.CannotResume || a.Events[0].Text == "" || len(a.Write) != 0 {
			t.Fatalf("%+v", a)
		}
		if again := c.(agent.LineTooLong).LineTooLong(); len(again.Events) != 0 {
			t.Fatalf("asked again: %+v", again)
		}
	}
	nothing := func(t *testing.T, c agent.Codec) {
		t.Helper()
		if a := c.(agent.LineTooLong).LineTooLong(); len(a.Events) != 0 || len(a.Write) != 0 {
			t.Fatalf("%+v", a)
		}
	}

	t.Run("opened, initialize answered", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id}, Options{})
		c.Open()
		feed(t, c, initialize, 0)
		cannotResume(t, c)
	})
	t.Run("rebuilt, initialize answered", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id}, Options{}) // as warm builds it, without Open
		feed(t, c, initialize, 0)
		cannotResume(t, c)
	})
	t.Run("confined, initialize answered", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id, Confine: &agent.Confinement{}}, Options{confinedInstructions: "instructions"})
		c.Open()
		feed(t, c, initialize, 0)
		cannotResume(t, c)
	})
	t.Run("before initialize is answered", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id}, Options{})
		c.Open()
		nothing(t, c)
	})
	t.Run("after the thread is reported", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id}, Options{})
		c.Open()
		feed(t, c, ready, 0)
		nothing(t, c)
	})
	t.Run("confined, after the answer", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id, Confine: &agent.Confinement{}}, Options{confinedInstructions: "instructions"})
		c.Open()
		feed(t, c, ready, 0)
		nothing(t, c)
	})
	t.Run("a new thread", func(t *testing.T) {
		c := NewCodec(agent.Spec{}, Options{})
		c.Open()
		feed(t, c, initialize, 0)
		nothing(t, c)
	})
	t.Run("ended", func(t *testing.T) {
		c := NewCodec(agent.Spec{ResumeID: id}, Options{})
		c.Open()
		feed(t, c, initialize, 0)
		c.Decode(agent.Output, []byte(`{"id":2,"error":{"code":-32600,"message":"no rollout found for thread id `+id+`"}}`))
		nothing(t, c)
	})
}
