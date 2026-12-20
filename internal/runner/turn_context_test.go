package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

type rejectsContext struct{ agent.Adapter }
type rejectsContextCodec struct{ agent.Codec }

func (a rejectsContext) NewCodec(s agent.Spec) agent.Codec {
	return rejectsContextCodec{a.Adapter.NewCodec(s)}
}
func (c rejectsContextCodec) Input(in agent.Input) (agent.Actions, error) {
	if strings.HasSuffix(in.Text, "reply missed") {
		return agent.Actions{Events: []agent.Event{{Kind: agent.TurnEnded, Input: in.ID, Status: agent.Failed, Reason: agent.NotDelivered}}}, nil
	}
	return c.Codec.Input(in)
}

func TestTurnContextSurvivesUndeliveredInput(t *testing.T) {
	rec := &recorder{inputs: map[string][]string{}}
	f := newFixture(t, options{wrap: func(a agent.Adapter) agent.Adapter { rec.Adapter = a; return rejectsContext{rec} }})
	f.start("reply hello")
	waitFor(t, "first turn", 15*time.Second, f.has("turn_ended", 1))
	first := true
	f.core.TurnContext = func(context.Context, *store.Tx, int64) (string, error) {
		if !first {
			return "", nil
		}
		first = false
		return "Changed: notes/plan.md\n\n", nil
	}
	send(t, owner(f.core), thread, "missed", "reply missed")
	waitFor(t, "failed input", 15*time.Second, f.has("turn_ended", 2))
	send(t, owner(f.core), thread, "after", "reply after")
	waitFor(t, "delivered input", 15*time.Second, func() bool { return withText(t, f.st, "text", "after") == 1 })
	send(t, owner(f.core), thread, "last", "reply last")
	waitFor(t, "last input", 15*time.Second, func() bool { return withText(t, f.st, "text", "last") == 1 })
	want := []string{"reply hello", "Changed: notes/plan.md\n\nreply after", "reply last"}
	if got := rec.of(f.root, 1); !slices.Equal(got, want) {
		t.Fatalf("inputs %q, want %q", got, want)
	}
}

func TestReplacementGetsTurnContext(t *testing.T) {
	conv := t.TempDir()
	rec := &recorder{inputs: map[string][]string{}}
	f := newFixture(t, options{conversations: conv, wrap: func(a agent.Adapter) agent.Adapter { rec.Adapter = a; return rec }})
	f.run.TurnContext = func(_ context.Context, _ *store.Tx, sid int64) (string, error) {
		if sid == 2 {
			return "Changed: notes/plan.md\n\n", nil
		}
		return "", nil
	}
	f.start("reply hello")
	waitFor(t, "first turn", 15*time.Second, f.has("turn_ended", 1))
	f.sleepNow(t, 1)
	files, _ := filepath.Glob(filepath.Join(conv, "*"))
	for _, p := range files {
		removeConversation(t, p)
	}
	send(t, owner(f.core), thread, "replacement", "reply after")
	waitFor(t, "replacement turn", 15*time.Second, func() bool { return withText(t, f.st, "text", "after") == 1 })
	got := rec.of(f.root, 2)
	if len(got) != 1 || !strings.Contains(got[0], "Changed: notes/plan.md\n\nreply after") {
		t.Fatalf("replacement inputs: %q", got)
	}
}

// A successful queued input consumes only its already owed prefix; context
// unique to another input that failed stays owed, without repeating success.
func TestQueuedTurnContextsSettleIndependently(t *testing.T) {
	f := newFixture(t, options{})
	f.start("reply hello")
	waitFor(t, "first turn", 15*time.Second, f.has("turn_ended", 1))
	ctx := context.Background()
	err := f.st.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET context='A' WHERE id=1`); err != nil {
			return err
		}
		for _, q := range []string{
			`INSERT INTO pending_inputs(id,session_id,data,context) VALUES(42,1,'{"text":"x","new_context":"B"}','AB')`,
			`INSERT INTO pending_inputs(id,session_id,data,context) VALUES(43,1,'{"text":"y","new_context":"C"}','C')`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		if err := clearReported(ctx, tx, 1, []agent.Event{{Kind: agent.TurnEnded, Input: "43", Reason: agent.NotDelivered, Status: agent.Failed}}); err != nil {
			return err
		}
		if err := preserveContext(ctx, tx, 1, "A"); err != nil {
			return err
		} // failed first input
		return clearReported(ctx, tx, 1, []agent.Event{{Kind: agent.InputTaken, Input: "42"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	var owed string
	if err := f.st.DB.QueryRow(`SELECT context FROM sessions WHERE id=1`).Scan(&owed); err != nil {
		t.Fatal(err)
	}
	if owed != "C" {
		t.Fatalf("owed %q, want only failed C", owed)
	}
}

func TestNewAgentPreservesNewPendingContexts(t *testing.T) {
	for _, written := range []string{"0", "1"} {
		t.Run("written="+written, func(t *testing.T) {
			f := newFixture(t, options{})
			f.start("reply hello")
			waitFor(t, "first turn", 15*time.Second, f.has("turn_ended", 1))
			if _, err := f.st.DB.Exec(`UPDATE sessions SET context='A' WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			if _, err := f.st.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data,context,written) VALUES(42,1,'{"text":"x","new_context":"B"}','AB',` + written + `)`); err != nil {
				t.Fatal(err)
			}
			first := firstInput{Context: "A"}
			if err := f.run.newAgent(context.Background(), 1, &first); err != nil {
				t.Fatal(err)
			}
			var owed string
			if err := f.st.DB.QueryRow(`SELECT context FROM sessions WHERE id=1`).Scan(&owed); err != nil {
				t.Fatal(err)
			}
			if owed != "AB" || first.Context != "AB" {
				t.Fatalf("owed %q, launch %q", owed, first.Context)
			}
		})
	}
}

// A codec error or a missing live agent drops the pending call through
// dropPending, rather than reporting a NotDelivered event.
func TestDroppedInputPreservesNewTurnContext(t *testing.T) {
	f := newFixture(t, options{})
	f.start("reply hello")
	waitFor(t, "first turn", 15*time.Second, f.has("turn_ended", 1))
	if _, err := f.st.DB.Exec(`UPDATE sessions SET context='A' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data,context) VALUES(42,1,'{"text":"x","new_context":"B"}','AB')`); err != nil {
		t.Fatal(err)
	}
	f.run.dropPending(42)
	f.run.dropPending(42) // repeated cleanup must not add the notice twice
	var owed string
	if err := f.st.DB.QueryRow(`SELECT context FROM sessions WHERE id=1`).Scan(&owed); err != nil {
		t.Fatal(err)
	}
	if owed != "AB" {
		t.Fatalf("owed %q, want AB", owed)
	}
}

type refusesContextLaunch struct{ agent.Adapter }

func (a refusesContextLaunch) Launch(agent.Spec) (agent.Launch, error) {
	return agent.Launch{}, errors.New("fixture launch refusal")
}

func TestEmptyTurnContextKeepsFailedLaunchInput(t *testing.T) {
	f := newFixture(t, options{wrap: func(a agent.Adapter) agent.Adapter { return refusesContextLaunch{a} }})
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','fixture','owner','creating',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,first_input) VALUES(1,1,'fake','creating',0,0,'{"dir":"core-retained"}')`,
	} {
		if _, err := f.st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	f.run.TurnContext = func(context.Context, *store.Tx, int64) (string, error) { return "", nil }
	err := f.run.Start(context.Background(), core.Launch{Session: 1, Thread: 1, Agent: "fake", Dir: t.TempDir(), Principal: "owner", Input: control.Input{Text: "not retained by core"}})
	if err == nil || !strings.Contains(err.Error(), "fixture launch refusal") {
		t.Fatalf("launch: %v", err)
	}
	var raw string
	if err := f.st.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != `{"dir":"core-retained"}` {
		t.Fatalf("empty hook replaced core's retained input: %s", raw)
	}
}

// Context salvage and the process turn boundary must commit or roll back
// together, including errors from the checked deletion and first-input write.
func TestNewAgentContextAndTurnBoundaryAtomic(t *testing.T) {
	for _, stage := range []string{"success", "delete", "boundary", "first_input"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t, options{})
			for _, q := range []string{
				`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','atomic','owner','idle',0,0)`,
				`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,context,first_input) VALUES(1,1,'fake','idle',0,0,'A','{"context":"A"}')`,
				`INSERT INTO turns(id,session_id,started_by,started_at,ended_at,status,background) VALUES(7,1,'caller',1,2,'completion',2)`,
				`INSERT INTO pending_inputs(id,session_id,data,context,written) VALUES(42,1,'{"text":"x","new_context":"B"}','AB',1)`,
			} {
				if _, err := f.st.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			trigger := map[string]string{
				"delete":      `CREATE TRIGGER refuse_step BEFORE DELETE ON pending_inputs BEGIN SELECT RAISE(ABORT, 'refuse step'); END`,
				"boundary":    `CREATE TRIGGER refuse_step BEFORE UPDATE OF agent_after_turn ON sessions BEGIN SELECT RAISE(ABORT, 'refuse step'); END`,
				"first_input": `CREATE TRIGGER refuse_step BEFORE UPDATE OF first_input ON sessions BEGIN SELECT RAISE(ABORT, 'refuse step'); END`,
			}[stage]
			if trigger != "" {
				if _, err := f.st.DB.Exec(trigger); err != nil {
					t.Fatal(err)
				}
			}
			first := firstInput{Context: "A"}
			err := f.run.newAgent(context.Background(), 1, &first)
			if (err == nil) != (stage == "success") {
				t.Fatalf("newAgent: %v", err)
			}
			var owed, raw string
			var boundary, pending int
			if err := f.st.DB.QueryRow(`SELECT context,first_input,agent_after_turn FROM sessions WHERE id=1`).Scan(&owed, &raw, &boundary); err != nil {
				t.Fatal(err)
			}
			var stored firstInput
			if err := json.Unmarshal([]byte(raw), &stored); err != nil {
				t.Fatal(err)
			}
			if err := f.st.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=42`).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			want, wantBoundary, wantPending := "AB", 7, 0
			if stage != "success" {
				want, wantBoundary, wantPending = "A", 0, 1
			}
			if owed != want || first.Context != want || stored.Context != want || boundary != wantBoundary || pending != wantPending {
				t.Fatalf("owed=%q first=%q stored=%q boundary=%d pending=%d; want %q/%d/%d", owed, first.Context, stored.Context, boundary, pending, want, wantBoundary, wantPending)
			}
			if stage != "success" {
				var context string
				var stale int
				if err := f.st.DB.QueryRow(`SELECT context,stale FROM pending_inputs WHERE id=42`).Scan(&context, &stale); err != nil {
					t.Fatal(err)
				}
				if context != "AB" || stale != 0 {
					t.Fatalf("pending rollback: context=%q stale=%d", context, stale)
				}
			}
		})
	}
}

// An input to a conversation marked by outside text carries the mark before
// what was owed. The mark is not owed: delivery consumes the owed context
// behind it, and a failed delivery does not make the mark owed.
func TestMarkedContextConsumesOwed(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,kind,created_at,updated_at) VALUES(1,'s','t','p','idle','conversation',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,context) VALUES(1,1,'fake','idle',0,0,'earlier')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	mark := store.OutsideLine([]control.OutsideText{{Kind: "web", ID: "x"}}) + "\n"
	owed := func() string {
		var c string
		if err := st.DB.QueryRow(`SELECT context FROM sessions WHERE id = 1`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if err := st.Update(ctx, func(tx *store.Tx) error { return consumeContext(ctx, tx, 1, mark+"earlier") }); err != nil {
		t.Fatal(err)
	}
	if got := owed(); got != "" {
		t.Fatalf("owed after delivery = %q, want none", got)
	}
	if err := st.Update(ctx, func(tx *store.Tx) error { return preserveContext(ctx, tx, 1, mark+"Changed: notes/plan.md\n") }); err != nil {
		t.Fatal(err)
	}
	if got := owed(); got != "Changed: notes/plan.md\n" {
		t.Fatalf("owed after a failed delivery = %q", got)
	}
}
