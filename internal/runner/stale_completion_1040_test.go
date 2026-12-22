package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// These fixtures use only existing captured output, isolated files and the
// real store/read/commit/warm path. They never start a host or an agent.
type attribution1040Fixture struct {
	*reader
	root string
}

func newAttribution1040(t *testing.T) *attribution1040Fixture {
	ad, err := claudecode.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	x := &attribution1040Fixture{reader: newReader(t, ad.NewCodec(agent.Spec{Approvals: agent.AllowAll})), root: t.TempDir()}
	if err := os.Mkdir(filepath.Join(x.root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), x.root)
	if err != nil {
		t.Fatal(err)
	}
	x.r.Store, x.r.Machine, x.lv.id = s, &session.Machine{Store: s}, 1
	t.Cleanup(func() { x.r.Store.Close() })
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'test','test','caller','idle',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'claude-code','idle',0,0)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return x
}

func capture1040(t *testing.T, file string) ([]byte, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../agent/claudecode/testdata/2.1.322", file))
	if err != nil {
		t.Fatal(err)
	}
	var p struct{ Prompt string }
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return b, p.Prompt
}

func (x *attribution1040Fixture) hooks1040(files ...string) {
	for _, file := range files {
		b, _ := capture1040(x.t, file)
		// Only the original hook envelope and isolated source address vary.
		line, err := json.Marshal(struct {
			Hook    string          `json:"hook"`
			Wait    bool            `json:"wait"`
			Payload json.RawMessage `json:"payload"`
		}{file, filepath.Base(file) == "03-PreToolUse.json", b})
		if err != nil {
			x.t.Fatal(err)
		}
		x.hooks(line)
	}
}

func (x *attribution1040Fixture) commit1040() batch {
	x.t.Helper()
	b := x.r.read(x.lv)
	if b.err != nil {
		x.t.Fatal(b.err)
	}
	if _, err := x.r.commit(x.lv, b); err != nil {
		x.t.Fatal(err)
	}
	x.lv.offset = b.offset
	for p, off := range b.files {
		x.lv.files[p] = off
	}
	return b
}

func (x *attribution1040Fixture) send1040(id int64, text string, written, deliver bool) {
	x.t.Helper()
	ctx := context.Background()
	var before string
	if err := x.r.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&before); err != nil {
		x.t.Fatal(err)
	}
	key := strconv.FormatInt(id, 10)
	if err := x.r.Machine.Apply(ctx, 1, session.Input{Kind: session.Send, Key: key, Text: text}); err != nil {
		x.t.Fatal(err)
	}
	o := &session.InputOrigin{Key: key, Text: text}
	if before == "idle" {
		if err := x.r.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id=1 AND ended_at IS NULL`).Scan(&o.Turn); err != nil {
			x.t.Fatal(err)
		}
	}
	b, _ := json.Marshal(session.PendingInput{Input: control.Input{Text: text}, Origin: o})
	if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data,written,written_text) VALUES(?,1,?,2,?)`, id, string(b), text); err != nil {
		x.t.Fatal(err)
	}
	if deliver {
		a, err := x.r.codecInput(x.lv, agent.Input{ID: key, Text: text, Written: written, WrittenText: &text})
		if err != nil || len(a.Events) != 0 {
			x.t.Fatalf("input: %+v, %v", a, err)
		}
	}
}

func (x *attribution1040Fixture) reopen1040() {
	x.t.Helper()
	if err := x.r.Store.Close(); err != nil {
		x.t.Fatal(err)
	}
	s, err := store.Open(context.Background(), x.root)
	if err != nil {
		x.t.Fatal(err)
	}
	x.r.Store, x.r.Machine = s, &session.Machine{Store: s}
	ad, _ := claudecode.New(nil)
	x.lv.codec = ad.NewCodec(agent.Spec{Approvals: agent.AllowAll})
	if _, err := x.r.warmIO(x.lv); err != nil {
		x.t.Fatal(err)
	}
}

func (x *attribution1040Fixture) count1040(q string, want int) {
	x.t.Helper()
	var got int
	if err := x.r.Store.DB.QueryRow(q).Scan(&got); err != nil || got != want {
		x.t.Fatalf("%s: got %d, want %d: %v", q, got, want, err)
	}
}

func TestTurnAttribution1040Replay(t *testing.T) {
	for _, held := range []bool{true, false} {
		t.Run(strconv.FormatBool(held), func(t *testing.T) {
			x := newAttribution1040(t)
			x.hooks1040("clear/hooks/01-SessionStart.json")
			x.commit1040()
			_, text := capture1040(t, "clear/hooks/02-UserPromptSubmit.json")
			if held {
				text = "held input, not the captured terminal prompt"
			}
			x.send1040(41, text, held, true)
			x.hooks1040("clear/hooks/02-UserPromptSubmit.json")
			x.commit1040()
			x.hooks1040("clear/hooks/04-SessionEnd.json")
			x.commit1040()
			x.reopen1040()
			before := x.lv.codec.(agent.TurnAttributor).TurnAttribution()
			x.reopen1040()
			if !reflect.DeepEqual(before, x.lv.codec.(agent.TurnAttributor).TurnAttribution()) {
				t.Fatal("metadata-only replay changed durable attribution")
			}
			x.send1040(43, "later input", false, false) // not handed to codec yet
			x.hooks1040("clear/hooks/03-Stop.json")
			b := x.commit1040()
			if held {
				if len(b.events) != 0 {
					t.Fatalf("stale completion produced events: %+v", b.events)
				}
				x.count1040(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
				x.count1040(`SELECT count(*) FROM pending_inputs WHERE id=41`, 0)
				x.count1040(`SELECT count(*) FROM turns WHERE trigger='41' AND reason='not delivered'`, 1)
			} else {
				x.count1040(`SELECT count(*) FROM turns WHERE trigger='41' AND status='completion'`, 1)
				x.count1040(`SELECT count(*) FROM turns WHERE trigger='43'`, 0)
			}
		})
	}
}

func TestTurnAttribution1040QuestionContinuation(t *testing.T) {
	for _, mode := range []string{"stop", "withdraw-stop", "same-batch", "answer", "reconciled"} {
		t.Run(mode, func(t *testing.T) {
			x := newAttribution1040(t)
			x.hooks1040("question/hooks/01-SessionStart.json", "question/hooks/02-UserPromptSubmit.json")
			x.commit1040()
			x.hooks1040("question/hooks/03-PreToolUse.json")
			if mode != "same-batch" {
				x.commit1040()
				x.reopen1040()
			}
			switch mode {
			case "withdraw-stop":
				x.hooks1040("question/hooks/04-PostToolUse.json")
			case "answer":
				var request string
				if err := x.r.Store.DB.QueryRow(`SELECT request FROM requests WHERE state='open'`).Scan(&request); err != nil {
					t.Fatal(err)
				}
				if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Answer, Request: request, Key: "answer", Text: "red"}); err != nil {
					t.Fatal(err)
				}
			case "reconciled":
				a := x.lv.codec.(agent.HookReconciler).ReconcileHooks(nil)
				if _, err := x.r.commit(x.lv, batch{events: a.Events, offset: x.lv.offset, files: x.lv.files}); err != nil {
					t.Fatal(err)
				}
			}
			x.hooks1040("question/hooks/05-Stop.json")
			x.commit1040()
			x.count1040(`SELECT count(*) FROM turns WHERE ended_at IS NULL`, 0)
			x.count1040(`SELECT count(*) FROM turns WHERE status='blocked'`, 1)
			x.count1040(`SELECT count(*) FROM turns WHERE status='completion'`, 1)
			x.count1040(`SELECT count(*) FROM sessions WHERE state='idle'`, 1)
		})
	}
}

func TestTurnAttribution1040LegacyQuestionContinuation(t *testing.T) {
	for _, mode := range []string{"answer", "event-only-answer", "interrupt"} {
		t.Run(mode, func(t *testing.T) {
			x := newAttribution1040(t)
			x.hooks1040("question/hooks/01-SessionStart.json", "question/hooks/02-UserPromptSubmit.json", "question/hooks/03-PreToolUse.json")
			x.commit1040()
			if _, err := x.r.Store.DB.Exec(`DELETE FROM session_reads WHERE start=-1 AND end=-1`); err != nil {
				t.Fatal(err)
			}
			x.reopen1040()
			if mode == "interrupt" {
				prefix := transcriptUpTo(t, "interrupt/transcript.jsonl", interruptMark)
				var item map[string]any
				if err := json.Unmarshal(prefix[len(prefix)-1], &item); err != nil {
					t.Fatal(err)
				}
				var hook struct {
					Prompt  string `json:"prompt_id"`
					Session string `json:"session_id"`
				}
				b, _ := capture1040(t, "question/hooks/02-UserPromptSubmit.json")
				if err := json.Unmarshal(b, &hook); err != nil {
					t.Fatal(err)
				}
				// Existing real interrupt with only lifecycle IDs relocated.
				item["promptId"], item["sessionId"] = hook.Prompt, hook.Session
				b, _ = json.Marshal(item)
				x.appendTo(filepath.Join(x.lv.dir, "transcript.jsonl"), b)
			} else {
				var request string
				if err := x.r.Store.DB.QueryRow(`SELECT request FROM requests WHERE state='open'`).Scan(&request); err != nil {
					t.Fatal(err)
				}
				if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Answer, Request: request, Key: "answer", Text: "red"}); err != nil {
					t.Fatal(err)
				}
				if _, err := x.lv.codec.Answer(agent.Answer{Request: request, Text: "red"}); err != nil {
					t.Fatal(err)
				}
				if mode == "event-only-answer" {
					x.send1040(42, "joining input", true, false)
					if _, err := x.r.commit(x.lv, batch{events: []agent.Event{{Kind: agent.TurnEnded, Input: "42", Status: agent.Failed, Reason: agent.NotDelivered}}, offset: x.lv.offset, files: x.lv.files}); err != nil {
						t.Fatal(err)
					}
				}
				x.hooks1040("question/hooks/04-PostToolUse.json", "question/hooks/05-Stop.json")
			}
			x.commit1040()
			x.count1040(`SELECT count(*) FROM turns WHERE ended_at IS NULL`, 0)
			x.count1040(`SELECT count(*) FROM requests WHERE state='open'`, 0)
			if mode == "interrupt" {
				x.count1040(`SELECT count(*) FROM turns WHERE reason='interrupted'`, 1)
			} else {
				x.count1040(`SELECT count(*) FROM turns WHERE status='completion'`, 1)
			}
			x.reopen1040()
			x.count1040(`SELECT count(*) FROM turns WHERE ended_at IS NULL`, 0)
		})
	}
}

func TestTurnAttribution1040LegacyReplay(t *testing.T) {
	x := newAttribution1040(t)
	x.hooks1040("clear/hooks/01-SessionStart.json")
	x.commit1040()
	x.send1040(41, "held input", true, true)
	x.hooks1040("clear/hooks/02-UserPromptSubmit.json")
	x.commit1040()
	x.hooks1040("clear/hooks/04-SessionEnd.json")
	x.commit1040()
	// Pre-contract read journals have no historical turn bindings. This
	// deliberately removes only the new metadata in this isolated database.
	if _, err := x.r.Store.DB.Exec(`DELETE FROM session_reads WHERE start=-1 AND end=-1`); err != nil {
		t.Fatal(err)
	}
	x.reopen1040()
	x.send1040(43, "later input", false, false)
	x.hooks1040("clear/hooks/03-Stop.json")
	if b := x.commit1040(); len(b.events) != 0 {
		t.Fatalf("unknown historical binding was treated as a fresh start: %+v", b.events)
	}
	x.count1040(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
}

func TestTurnAttribution1040LegacyInFlightDelivery(t *testing.T) {
	for _, scenario := range []string{"plain", "failure"} {
		for _, queued := range []bool{false, true} {
			t.Run(scenario+"/queued="+strconv.FormatBool(queued), func(t *testing.T) {
				x := newAttribution1040(t)
				x.hooks1040(scenario + "/hooks/01-SessionStart.json")
				x.commit1040()
				_, text := capture1040(t, scenario+"/hooks/02-UserPromptSubmit.json")
				x.send1040(41, text, false, true)
				x.hooks1040(scenario + "/hooks/02-UserPromptSubmit.json")
				x.commit1040()
				// Model an upgrade while the native prompt is still running:
				// no SessionEnd has settled the codec's lifecycle.
				if _, err := x.r.Store.DB.Exec(`DELETE FROM session_reads WHERE start=-1 AND end=-1`); err != nil {
					t.Fatal(err)
				}
				x.reopen1040()
				x.send1040(43, "next input", false, false)
				if queued {
					a, err := x.r.codecInput(x.lv, agent.Input{ID: "43", Text: "next input"})
					if err != nil || len(a.Keys) != 0 {
						t.Fatalf("input before native end: %+v, %v", a, err)
					}
				}
				end := "03-Stop.json"
				if scenario == "failure" {
					end = "03-StopFailure.json"
				}
				x.hooks1040(scenario + "/hooks/" + end)
				b := x.commit1040()
				if len(b.events) != 0 {
					t.Fatalf("unknown historical completion emitted events: %+v", b.events)
				}
				x.count1040(`SELECT count(*) FROM turns WHERE trigger='41' AND ended_at IS NULL`, 1)
				if queued {
					var pastes int
					for _, a := range b.actions {
						for _, key := range a.Keys {
							if key.Paste == "next input" {
								pastes++
							}
						}
					}
					if pastes != 1 {
						t.Fatalf("native end released %d queued pastes, want 1", pastes)
					}
				} else {
					x.reopen1040()
					a, err := x.r.codecInput(x.lv, agent.Input{ID: "43", Text: "next input"})
					if err != nil || len(a.Keys) != 1 || a.Keys[0].Paste != "next input" {
						t.Fatalf("input after native end/replay: %+v, %v", a, err)
					}
				}
			})
		}
	}
}

func TestTurnAttribution1040TakenInCompletion(t *testing.T) {
	for _, timing := range []string{"idle", "before-read", "before-commit"} {
		t.Run(timing, func(t *testing.T) {
			x := newAttribution1040(t)
			x.lv.codec = (&claudecode.Adapter{}).NewCodec(agent.Spec{Approvals: agent.AllowAll, TakenIn: true})
			if _, err := x.r.commit(x.lv, batch{events: x.lv.codec.Open().Events}); err != nil {
				t.Fatal(err)
			}
			if timing == "before-read" {
				x.send1040(43, "later input", false, false)
			}
			x.hooks1040("plain/hooks/03-Stop.json")
			b := x.r.read(x.lv)
			if b.err != nil {
				t.Fatal(b.err)
			}
			if timing == "before-commit" {
				x.send1040(43, "later input", false, false)
			}
			if _, err := x.r.commit(x.lv, b); err != nil {
				t.Fatal(err)
			}
			var final bool
			for _, e := range b.events {
				final = final || e.Kind == agent.Text && e.Final
			}
			if final != (timing != "before-read") {
				t.Fatalf("taken-in output boundary: final=%v events=%+v", final, b.events)
			}
			x.count1040(`SELECT count(*) FROM turns WHERE ended_at IS NOT NULL`, 0)
			if timing == "idle" {
				x.count1040(`SELECT count(*) FROM turns`, 0)
			} else {
				x.count1040(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
			}
		})
	}
}

func TestTurnAttribution1040MultipleStartsInBatch(t *testing.T) {
	x := newAttribution1040(t)
	x.hooks1040("plain/hooks/01-SessionStart.json", "plain/hooks/02-UserPromptSubmit.json", "plain/hooks/03-Stop.json",
		"clear/hooks/05-SessionStart.json", "clear/hooks/06-UserPromptSubmit.json", "clear/hooks/07-Stop.json")
	x.commit1040()
	x.count1040(`SELECT count(*) FROM turns WHERE status='completion'`, 2)
	x.count1040(`SELECT count(*) FROM turns WHERE ended_at IS NULL`, 0)
	before := x.lv.codec.(agent.TurnAttributor).TurnAttribution()
	x.reopen1040()
	if !reflect.DeepEqual(before, x.lv.codec.(agent.TurnAttributor).TurnAttribution()) {
		t.Fatal("multiple lifecycle segments were not durably bound")
	}
}

func TestTurnAttribution1040AnswerBetweenReadAndCommit(t *testing.T) {
	x := newAttribution1040(t)
	x.hooks1040("question/hooks/01-SessionStart.json", "question/hooks/02-UserPromptSubmit.json", "question/hooks/03-PreToolUse.json")
	x.commit1040()
	x.hooks1040("question/hooks/05-Stop.json")
	b := x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	var request string
	if err := x.r.Store.DB.QueryRow(`SELECT request FROM requests WHERE state='open'`).Scan(&request); err != nil {
		t.Fatal(err)
	}
	if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Answer, Request: request, Key: "answer", Text: "red"}); err != nil {
		t.Fatal(err)
	}
	// Delivery is deliberately still pending. Correlation must not ACK it.
	if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,request,data) VALUES(99,1,?,'{"text":"red"}')`, request); err != nil {
		t.Fatal(err)
	}
	if _, err := x.r.commit(x.lv, b); err != nil {
		t.Fatal(err)
	}
	x.count1040(`SELECT count(*) FROM turns WHERE trigger='answer' AND status='completion'`, 1)
	x.count1040(`SELECT count(*) FROM pending_inputs WHERE id=99 AND written=0`, 1)
	if _, err := x.lv.codec.Answer(agent.Answer{Request: request, Text: "red"}); err == nil {
		t.Fatal("completed native hook accepted a fabricated answer delivery")
	}
}

func TestTurnAttribution1040JournalValidation(t *testing.T) {
	a := agent.TurnAttribution{Current: 7, Native: "opaque", Turns: map[string]int64{"opaque": 7}}
	rd := attributionRead(a)
	got, err := readAttribution(rd)
	if err != nil || !reflect.DeepEqual(&a, got) {
		t.Fatal(got, err)
	}
	// An agent-provided file with exactly this name remains an ordinary file.
	rd.start, rd.end = 0, 100
	if got, err := readAttribution(rd); got != nil || err != nil {
		t.Fatal("external file impersonated metadata", got, err)
	}
	if _, err := readAttribution(readRange{path: attributionPrefix + "invalid", start: -1, end: -1}); err == nil {
		t.Fatal("malformed metadata accepted")
	}
}

// The scheduling and input failure are synthetic; parsed hooks remain the
// unchanged question capture. Answer delivery removes the codec's request,
// so Stop cannot rely on RequestWithdrawn to bind the successor turn.
func TestTurnAttribution1040EventOnlyAnswerContinuation(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(strconv.FormatBool(replay), func(t *testing.T) {
			x := newAttribution1040(t)
			x.hooks1040("question/hooks/01-SessionStart.json")
			x.commit1040()
			x.send1040(41, "unreported text still in the editor", true, true)
			x.hooks1040("question/hooks/02-UserPromptSubmit.json", "question/hooks/03-PreToolUse.json")
			x.commit1040()
			var request string
			if err := x.r.Store.DB.QueryRow(`SELECT request FROM requests WHERE state='open'`).Scan(&request); err != nil {
				t.Fatal(err)
			}
			if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Answer, Request: request, Key: "answer", Text: "red"}); err != nil {
				t.Fatal(err)
			}
			answer, err := x.lv.codec.Answer(agent.Answer{Request: request, Text: "red"})
			if err != nil || len(answer.Reply) != 1 || len(answer.Events) != 0 {
				t.Fatalf("answer: %+v, %v", answer, err)
			}
			// No host hook is contacted. Only the in-memory codec records
			// its answer, followed by another accepted, joining input.
			x.send1040(42, "follow-up before another read", false, false)
			if _, err := x.r.Store.DB.Exec(`UPDATE pending_inputs SET written=0 WHERE id=42`); err != nil {
				t.Fatal(err)
			}
			failed, err := x.r.codecInput(x.lv, agent.Input{ID: "42", Text: "follow-up before another read"})
			if err != nil || len(failed.Events) != 1 || len(failed.Keys) != 0 || failed.Events[0].Kind != agent.TurnEnded || failed.Events[0].Input != "42" || failed.Events[0].Reason != agent.NotDelivered {
				t.Fatalf("held-box input failure: %+v, %v", failed, err)
			}
			b := batch{events: failed.Events, offset: x.lv.offset, files: x.lv.files}
			if _, err := x.r.commit(x.lv, b); err != nil {
				t.Fatal(err)
			}
			x.count1040(`SELECT count(*) FROM turns WHERE trigger='answer' AND ended_at IS NULL`, 1)
			x.count1040(`SELECT count(*) FROM pending_inputs WHERE id=42`, 0)
			x.count1040(`SELECT count(*) FROM pending_inputs WHERE id=41`, 1)
			if replay {
				x.reopen1040()
			}
			x.hooks1040("question/hooks/05-Stop.json")
			completion := x.commit1040()
			if len(completion.events) == 0 {
				t.Fatal("event-only commit made the answered prompt's completion stale")
			}
			x.count1040(`SELECT count(*) FROM turns WHERE trigger='answer' AND status='completion'`, 1)
			x.count1040(`SELECT count(*) FROM turns WHERE ended_at IS NULL`, 0)
			x.count1040(`SELECT count(*) FROM pending_inputs WHERE id=41`, 1)
		})
	}
}

// Negative control: an event-only input failure must not attach a retired
// native prompt to a new caller turn. Only a durable Answer proves continuation.
func TestTurnAttribution1040EventOnlySendDoesNotContinue(t *testing.T) {
	x := newAttribution1040(t)
	x.hooks1040("clear/hooks/01-SessionStart.json")
	x.commit1040()
	x.send1040(41, "held original input", true, true)
	x.hooks1040("clear/hooks/02-UserPromptSubmit.json", "clear/hooks/04-SessionEnd.json")
	x.commit1040()
	x.send1040(43, "new caller turn", false, false)
	x.send1040(44, "joined input that could not be delivered", false, false)
	b := batch{offset: x.lv.offset, files: x.lv.files, events: []agent.Event{{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.NotDelivered, Input: "44"}}}
	if _, err := x.r.commit(x.lv, b); err != nil {
		t.Fatal(err)
	}
	x.reopen1040()
	x.hooks1040("clear/hooks/03-Stop.json")
	if b := x.commit1040(); len(b.events) != 0 {
		t.Fatalf("ordinary Send rebound a retired native prompt: %+v", b.events)
	}
	x.count1040(`SELECT count(*) FROM turns WHERE trigger='43' AND ended_at IS NULL`, 1)
	x.count1040(`SELECT count(*) FROM pending_inputs WHERE id=44`, 0)
}
