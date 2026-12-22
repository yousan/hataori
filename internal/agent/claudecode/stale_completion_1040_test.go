package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// These are scheduling regressions assembled from unchanged real captures,
// not a claim that the composite race was captured from a live agent. The
// held input is restored as Written, as after a daemon reconnect. SessionEnd
// is deliberately read before the old prompt's Stop or StopFailure.
func TestStaleCompletion1040(t *testing.T) {
	for _, old := range []struct{ name, start, prompt, end, closed string }{
		{"stop", "clear/hooks/01-SessionStart.json", "clear/hooks/02-UserPromptSubmit.json", "clear/hooks/03-Stop.json", "clear/hooks/04-SessionEnd.json"},
		{"failure", "failure/hooks/01-SessionStart.json", "failure/hooks/02-UserPromptSubmit.json", "failure/hooks/03-StopFailure.json", "failure/hooks/04-SessionEnd.json"},
	} {
		for _, restart := range []string{"none", "before-end", "before-commit", "after-commit", "later-turn"} {
			t.Run(old.name+"/"+restart, func(t *testing.T) {
				h := newStale1040Machine(t)
				h.hook("start", old.start)
				// This accepted input owns the open caller turn. A terminal
				// prompt gets there first, leaving the caller's paste held.
				h.send(41, heldText, true)
				h.hook("old", old.prompt)
				h.send(42, "another held input", true)
				if restart == "before-end" {
					h.restart()
				}
				if restart == "before-commit" {
					// Decode consumed the hold only in memory. Losing those
					// actions must leave the durable inputs for the next read.
					decodeFile(t, h.c, "closed", old.closed)
					h.restart()
				}
				cleanup := h.hook("closed", old.closed)
				var inputs []string
				for _, e := range cleanup.Events {
					if e.Kind == agent.TurnEnded {
						if e.Status != agent.Failed || e.Reason != agent.NotDelivered || e.RetainInput {
							t.Fatalf("cleanup retained or misclassified an input: %+v", e)
						}
						inputs = append(inputs, e.Input)
					}
				}
				if len(inputs) != 2 || inputs[0] != "41" || inputs[1] != "42" {
					t.Fatalf("cleanup inputs %q, want 41 then 42", inputs)
				}
				h.wantCount(`SELECT count(*) FROM pending_inputs`, 0)
				h.wantCount(`SELECT count(*) FROM events WHERE kind='input_failed'`, 1)
				h.wantCount(`SELECT count(*) FROM turns WHERE trigger='41' AND status='failure' AND reason='not delivered'`, 1)
				if restart == "after-commit" {
					h.restart()
				}
				// Re-reading the same recorded call does not clean up twice.
				if a := h.hook("closed", old.closed); len(a.Events) != 0 {
					t.Fatalf("duplicate cleanup: %+v", a.Events)
				}
				h.hook("new-session", "clear/hooks/05-SessionStart.json")
				h.send(43, prompt(t, "clear/hooks/06-UserPromptSubmit.json"), false)
				// Send opens the machine's turn before the codec sees its
				// prompt. The retired prompt must not finish that turn either.
				if a := h.hook("late-before-prompt", old.end); len(a.Events) != 0 {
					t.Errorf("stale completion before prompt emitted %+v", a.Events)
				}
				h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
				h.hook("new", "clear/hooks/06-UserPromptSubmit.json")
				if restart == "later-turn" {
					h.restart()
				}
				// The old completion must not produce a final answer or a
				// turn end for the machine that is now running input 43.
				stale := h.hook("late-old", old.end)
				if len(stale.Events) != 0 {
					t.Errorf("stale completion emitted %+v", stale.Events)
				}
				h.wantOpen("43")
				h.hook("new-end", "clear/hooks/07-Stop.json")
				h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43' AND status='completion' AND reason=''`, 1)
				h.wantCount(`SELECT count(*) FROM turns WHERE ended_at IS NULL`, 0)
				h.wantCount(`SELECT count(*) FROM events WHERE kind='input_failed'`, 1)
				h.wantCount(`SELECT count(*) FROM pending_inputs`, 0)
				if by, id := h.c.starter(heldText); by == agent.ByCaller {
					t.Fatalf("cleaned input resurrected as %q", id)
				}
			})
		}
	}
}

func TestStaleCompletion1040WithoutHold(t *testing.T) {
	for _, scenario := range []string{"plain", "failure"} {
		t.Run(scenario, func(t *testing.T) {
			h := newStale1040Machine(t)
			h.hook("start", scenario+"/hooks/01-SessionStart.json")
			file := scenario + "/hooks/02-UserPromptSubmit.json"
			h.send(41, prompt(t, file), false)
			h.hook("old", file)
			end, outcome, reason := "03-Stop.json", "completion", ""
			if scenario == "failure" {
				end, outcome, reason = "03-StopFailure.json", "failure", "api_error"
			}
			end = scenario + "/hooks/" + end
			h.hook("old-end", end)
			var gotOutcome, gotReason string
			if err := h.m.Store.DB.QueryRow(`SELECT status, reason FROM turns WHERE trigger='41'`).Scan(&gotOutcome, &gotReason); err != nil || gotOutcome != outcome || gotReason != reason {
				t.Fatalf("normal end %q/%q: %v", gotOutcome, gotReason, err)
			}
			h.send(43, prompt(t, "clear/hooks/06-UserPromptSubmit.json"), false)
			if a := h.hook("late-before-prompt", end); len(a.Events) != 0 {
				t.Errorf("stale no-hold completion before prompt: %+v", a.Events)
			}
			h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
			h.hook("new", "clear/hooks/06-UserPromptSubmit.json")
			if a := h.hook("late-old", end); len(a.Events) != 0 {
				t.Errorf("stale no-hold completion: %+v", a.Events)
			}
			h.wantOpen("43")
			h.hook("new-end", "clear/hooks/07-Stop.json")
			h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43' AND status='completion'`, 1)
		})
	}
}

// The transcript is a second source of turn ends. Delay its real interrupt
// line until a later prompt in that same captured conversation is running.
func TestStaleCompletion1040Transcript(t *testing.T) {
	h := newStale1040Machine(t)
	base := "../2.1.331/interrupt_background/"
	h.hook("start", base+"hooks/01-SessionStart.json")
	h.send(41, heldText, true)
	h.hook("old", base+"hooks/12-UserPromptSubmit.json")
	h.hook("closed", base+"hooks/21-SessionEnd.json")
	h.hook("ready-again", base+"hooks/01-SessionStart.json")
	h.send(43, prompt(t, base+"hooks/17-UserPromptSubmit.json"), false)
	h.hook("new", base+"hooks/17-UserPromptSubmit.json")
	found := false
	for _, line := range lines(t, base+"transcript.jsonl") {
		if !strings.Contains(string(line), interruptedLine) {
			continue
		}
		found = true
		a := h.c.Decode(agent.File, line)
		h.apply(a)
		if len(a.Events) != 0 {
			t.Errorf("stale transcript interrupt emitted %+v", a.Events)
		}
	}
	if !found {
		t.Fatal("capture has no interrupt")
	}
	h.wantOpen("43")
	h.hook("new-end", base+"hooks/18-Stop.json")
	h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43' AND status='completion'`, 1)
}

// Warm replays committed reads before restoring pending inputs. After the
// held cleanup committed, the holds are gone; an otherwise identical
// no-hold history still has its original turn open. A new Send opens a
// later turn only in the first history. Durable attribution must preserve
// the difference without restoring historical inputs or paste state.
func TestStaleCompletion1040BeforePromptAfterReplay(t *testing.T) {
	var machines []*stale1040Machine
	for _, held := range []bool{true, false} {
		h := newStale1040Machine(t)
		h.hook("start", "clear/hooks/01-SessionStart.json")
		text := prompt(t, "clear/hooks/02-UserPromptSubmit.json")
		if held {
			text = heldText
		}
		h.send(41, text, held)
		h.hook("old", "clear/hooks/02-UserPromptSubmit.json")
		h.hook("closed", "clear/hooks/04-SessionEnd.json")
		h.restart()
		h.send(43, prompt(t, "clear/hooks/06-UserPromptSubmit.json"), false)
		machines = append(machines, h)
	}
	if machines[0].c.TurnAttribution().Current == machines[1].c.TurnAttribution().Current {
		t.Fatal("the two histories lost their distinct durable turn identities")
	}
	for i, h := range machines {
		t.Run([]string{"held", "no-hold"}[i], func(t *testing.T) {
			h.t = t
			h.hook("late-old", "clear/hooks/03-Stop.json")
			if i == 0 {
				h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
			} else {
				h.wantCount(`SELECT count(*) FROM turns WHERE trigger='41' AND status='completion'`, 1)
				h.wantCount(`SELECT count(*) FROM turns WHERE trigger='43'`, 0)
			}
		})
	}
}

type stale1040Machine struct {
	t       *testing.T
	root    string
	m       *session.Machine
	c       *codec
	history []stale1040Read
}

type stale1040Read struct {
	id, file      string
	before, after agent.TurnAttribution
}

func newStale1040Machine(t *testing.T) *stale1040Machine {
	t.Helper()
	h := &stale1040Machine{t: t, root: t.TempDir(), c: newTestCodec()}
	if err := os.Mkdir(filepath.Join(h.root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), h.root)
	if err != nil {
		t.Fatal(err)
	}
	h.m = &session.Machine{Store: s}
	t.Cleanup(func() { h.m.Store.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 'test', 'test', 'caller', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'fake', 'idle', 0, 0)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *stale1040Machine) hook(id, file string) Actions {
	h.t.Helper()
	before := h.syncAttribution()
	a := decodeFile(h.t, h.c, id, file)
	h.apply(a)
	h.history = append(h.history, stale1040Read{id: id, file: file, before: before, after: h.c.TurnAttribution()})
	return a
}

func (h *stale1040Machine) syncAttribution() agent.TurnAttribution {
	a := h.c.TurnAttribution()
	if err := h.m.Store.DB.QueryRow(`SELECT coalesce((SELECT id FROM turns WHERE ended_at IS NULL),0),state='waiting' FROM sessions WHERE id=1`).Scan(&a.Current, &a.Waiting); err != nil {
		h.t.Fatal(err)
	}
	h.c.RestoreTurnAttribution(a)
	return a
}

// Use the real machine and durable pending rows. This harness models the
// runner's event numbering and atomic acknowledgement/removal of inputs;
// it runs no terminal, process, provider or runner I/O.
func (h *stale1040Machine) apply(a Actions) {
	h.t.Helper()
	ctx := context.Background()
	attribution := h.c.TurnAttribution()
	err := h.m.Store.Update(ctx, func(tx *store.Tx) error {
		var seq uint64
		if err := tx.QueryRowContext(ctx, `SELECT last_seq FROM sessions WHERE id=1`).Scan(&seq); err != nil {
			return err
		}
		for _, e := range a.Events {
			if e.Kind == agent.TurnEnded && e.Input == "" && e.NativeTurn != "" && e.Turn == 0 {
				e.Turn = attribution.Turns[e.NativeTurn]
			}
			seq++
			e.Seq = seq
			if err := h.m.ApplyTx(ctx, tx, 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM turns WHERE ended_at IS NULL),0),state='waiting' FROM sessions WHERE id=1`).Scan(&attribution.Current, &attribution.Waiting); err != nil {
				return err
			}
			if e.NativeTurn != "" && (e.Kind == agent.TurnStarted || e.Kind == agent.RequestWithdrawn) && attribution.Current != 0 {
				if attribution.Turns == nil {
					attribution.Turns = map[string]int64{}
				}
				attribution.Native = e.NativeTurn
				attribution.Turns[e.NativeTurn] = attribution.Current
			}
			if e.Kind == agent.TurnStarted || e.Kind == agent.InputTaken || (e.Kind == agent.TurnEnded && !e.RetainInput && (e.Reason == agent.NotDelivered || e.Reason == agent.NotTaken || e.Status == agent.Interrupted)) {
				if _, err := tx.ExecContext(ctx, `DELETE FROM pending_inputs WHERE session_id=1 AND request='' AND id=?`, e.Input); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		h.t.Fatalf("apply %+v: %v", a.Events, err)
	}
	h.c.RestoreTurnAttribution(attribution)
}

func (h *stale1040Machine) send(id int64, text string, written bool) {
	h.t.Helper()
	ctx, key := context.Background(), strconv.FormatInt(id, 10)
	var before string
	if err := h.m.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&before); err != nil {
		h.t.Fatal(err)
	}
	if err := h.m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: key, Text: text}); err != nil {
		h.t.Fatal(err)
	}
	o := &session.InputOrigin{Key: key, Text: text}
	if before == "idle" {
		if err := h.m.Store.DB.QueryRow(`SELECT id FROM turns WHERE ended_at IS NULL`).Scan(&o.Turn); err != nil {
			h.t.Fatal(err)
		}
	}
	b, err := json.Marshal(session.PendingInput{Input: control.Input{Text: text}, Origin: o})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.m.Store.DB.Exec(`INSERT INTO pending_inputs (id, session_id, data, written, written_text) VALUES (?, 1, ?, 2, ?)`, id, string(b), text); err != nil {
		h.t.Fatal(err)
	}
	h.syncAttribution()
	a, err := h.c.Input(agent.Input{ID: key, Text: text, Written: written, WrittenText: &text})
	if err != nil {
		h.t.Fatal(err)
	}
	h.apply(a)
}

func (h *stale1040Machine) restart() {
	h.t.Helper()
	if err := h.m.Store.Close(); err != nil {
		h.t.Fatal(err)
	}
	s, err := store.Open(context.Background(), h.root)
	if err != nil {
		h.t.Fatal(err)
	}
	h.m = &session.Machine{Store: s}
	h.c = newTestCodec()
	// Runner.warm replays recorded reads without committing their output,
	// then handOverWritten restores only still-pending written inputs.
	for _, r := range h.history {
		h.c.RestoreTurnAttribution(r.before)
		decodeFile(h.t, h.c, r.id, r.file)
		h.c.RestoreTurnAttribution(r.after)
	}
	rows, err := s.DB.Query(`SELECT id, written_text FROM pending_inputs WHERE session_id=1 AND written!=0 ORDER BY id`)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, text string
		if err := rows.Scan(&id, &text); err != nil {
			h.t.Fatal(err)
		}
		a, err := h.c.Input(agent.Input{ID: id, Text: text, Written: true, WrittenText: &text})
		if err != nil || len(a.Keys) != 0 || len(a.Events) != 0 {
			h.t.Fatalf("restore %s: %+v, %v", id, a, err)
		}
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
}

func (h *stale1040Machine) wantCount(q string, want int) {
	h.t.Helper()
	var got int
	if err := h.m.Store.DB.QueryRow(q).Scan(&got); err != nil || got != want {
		h.t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
	}
}

func (h *stale1040Machine) wantOpen(key string) {
	h.t.Helper()
	var state, trigger string
	if err := h.m.Store.DB.QueryRow(`SELECT s.state, t.trigger FROM sessions s JOIN turns t ON t.session_id=s.id AND t.ended_at IS NULL WHERE s.id=1`).Scan(&state, &trigger); err != nil || state != "running" || trigger != key {
		h.t.Fatalf("open turn: state %q, trigger %q, want running/%s: %v", state, trigger, key, err)
	}
	if !h.c.running {
		h.t.Fatal("codec became idle before the new prompt ended")
	}
}
