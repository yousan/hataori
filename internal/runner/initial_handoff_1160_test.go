package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// observeHandoff is a fake delivery boundary around the real pure codec.
// Recovery must reconstruct written input without producing terminal keys.
type observeHandoff struct {
	agent.Codec
	writes int
}

func (c *observeHandoff) TurnAttribution() agent.TurnAttribution {
	return c.Codec.(agent.TurnAttributor).TurnAttribution()
}

func (c *observeHandoff) RestoreTurnAttribution(a agent.TurnAttribution) {
	c.Codec.(agent.TurnAttributor).RestoreTurnAttribution(a)
}

func (c *observeHandoff) Input(in agent.Input) (agent.Actions, error) {
	a, err := c.Codec.Input(in)
	c.writes += len(a.Keys) + len(a.Write)
	return a, err
}

type missingReadSession struct {
	machineio.Session
	path string
}

func (s missingReadSession) Read(ctx context.Context, source machineio.Source, off int64, limit int) (machineio.Range, error) {
	if source.Name == s.path {
		return machineio.Range{}, &machineio.ReadError{State: "missing"}
	}
	return s.Session.Read(ctx, source, off, limit)
}

// The captured SessionStart advertises a transcript. Its existence timing is
// deliberately controlled here: no provider, host or process is started. A CLI
// that creates that file only after input must not deadlock its own first turn.
func TestInitialHandoffBeforeTranscriptExists(t *testing.T) {
	x := storedReader(t, claudeCodec(t))
	x.r.Machine = &session.Machine{Store: x.r.Store}
	path := filepath.Join(x.lv.dir, "transcript.jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var prompt struct{ Prompt string }
	if err := json.Unmarshal([]byte(captured(t, "plain/hooks/02-UserPromptSubmit.json", nil)), &prompt); err != nil {
		t.Fatal(err)
	}
	first, _ := json.Marshal(firstInput{Principal: "owner", Key: "initial", Text: prompt.Prompt})
	for _, q := range []string{`UPDATE threads SET state='creating' WHERE id=1`, `UPDATE sessions SET state='creating' WHERE id=1`} {
		if _, err := x.r.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=1`, string(first)); err != nil {
		t.Fatal(err)
	}
	x.hooks(hookLine("start", captured(t, "plain/hooks/01-SessionStart.json", nil)))
	commit := func() *firstInput {
		t.Helper()
		b := x.r.read(x.lv)
		if b.err != nil {
			t.Fatalf("startup/turn batch blocked: %v", b.err)
		}
		f, err := x.r.commit(x.lv, b)
		if err != nil {
			t.Fatal(err)
		}
		x.lv.offset = b.offset
		x.lv.files = b.files
		return f
	}
	f := commit()
	if f == nil || f.Text != prompt.Prompt || f.Principal != "owner" || f.Key != "initial" || f.TurnID == 0 {
		t.Fatalf("initial input was not accepted intact: %+v", f)
	}
	a, err := x.r.codecInput(x.lv, agent.Input{ID: firstInputID, Text: f.Input().ForAgent()})
	if err != nil || len(a.Keys) != 1 || a.Keys[0].Paste != prompt.Prompt || len(a.Inputs) != 1 || a.Inputs[0] != firstInputID {
		t.Fatalf("first paste: %+v, %v", a, err)
	}
	// A fake holder accepts these keys. Exercise the runner's durable write
	// marker without opening a terminal or sending anything to a live session.
	if err := x.r.markWritten(x.lv, a.Inputs, a.InputText); err != nil {
		t.Fatal(err)
	}
	if f := commit(); f != nil {
		t.Fatalf("a second poll offered the first input again: %+v", f)
	}
	// Reconstruct while the file is still absent, including the exact written
	// input. Recovery must neither require the file nor offer another paste.
	x.lv = x.rebuild(claudeCodec(t))
	if x.lv.readErr != nil {
		t.Fatal(x.lv.readErr)
	}
	observed := &observeHandoff{Codec: x.lv.codec}
	x.lv.codec = observed
	x.r.handOverWritten(x.lv)
	if observed.writes != 0 {
		t.Fatalf("recovery produced %d additional writes", observed.writes)
	}
	if f := commit(); f != nil {
		t.Fatalf("recovery offered an already written input: %+v", f)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("reading created the transcript: %v", err)
	}
	// The actual captured prompt acknowledges the input and ends exactly one
	// caller turn once the transcript appears. Relocate only its path.
	b, err := os.ReadFile(filepath.Join(captures, "plain/transcript.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	x.hooks(hookLine("prompt", captured(t, "plain/hooks/02-UserPromptSubmit.json", nil)),
		hookLine("stop", captured(t, "plain/hooks/03-Stop.json", nil)))
	if f := commit(); f != nil {
		t.Fatalf("acknowledgement offered another input: %+v", f)
	}
	x.lv = x.rebuild(claudeCodec(t))
	if x.lv.readErr != nil {
		t.Fatal(x.lv.readErr)
	}
	if f := commit(); f != nil {
		t.Fatalf("completed input was offered after recovery: %+v", f)
	}
	var state, fi string
	var turns, inputs, ended int
	if err := x.r.Store.DB.QueryRow(`SELECT state,first_input FROM sessions WHERE id=1`).Scan(&state, &fi); err != nil {
		t.Fatal(err)
	}
	if err := x.r.Store.DB.QueryRow(`SELECT count(*),count(ended_at) FROM turns WHERE session_id=1`).Scan(&turns, &ended); err != nil {
		t.Fatal(err)
	}
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='input'`).Scan(&inputs); err != nil {
		t.Fatal(err)
	}
	if state != "idle" || fi != "" || turns != 1 || inputs != 1 || ended != 1 {
		t.Fatalf("state=%s first=%q turns=%d inputs=%d ended=%d", state, fi, turns, inputs, ended)
	}
}

func TestMissingFollowedSourceStillRefusesLostHistory(t *testing.T) {
	for _, mode := range []string{"host log", "nonzero offset", "bound empty file", "bound read disappears", "persisted binding", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			x := storedReader(t, fakeTerminalCodec(t))
			path := filepath.Join(x.lv.dir, "transcript.jsonl")
			x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
			x.commitStep()
			if mode == "host log" {
				path = filepath.Join(x.lv.dir, "events.ndjson")
			} else {
				x.lv.files[path] = 0
			}
			switch mode {
			case "nonzero offset":
				x.lv.files[path] = 1
			case "bound read disappears":
				x.lv.io = missingReadSession{Session: x.lv.io, path: path}
			case "bound empty file", "persisted binding":
				s, err := x.r.sourceFor(x.lv, path)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "persisted binding" {
					if _, err := x.r.Store.DB.Exec(`INSERT INTO session_io_sources(session_id,path,handle,generation) VALUES(1,?,?,?)`, path, s.Handle, s.Generation); err != nil {
						t.Fatal(err)
					}
					x.lv.io = nil // openIO must load and respect the durable binding
				}
			}
			if mode != "bound read disappears" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "unreadable" {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			b := x.r.read(x.lv)
			var failure *machineio.ReadError
			want := "missing"
			if mode == "unreadable" {
				want = "unreadable"
			}
			if !errors.As(b.err, &failure) || failure.State != want {
				t.Fatalf("read=%v, want %s refusal", b.err, want)
			}
		})
	}
}

func TestAbsentTranscriptDoesNotBypassInitialRevalidation(t *testing.T) {
	x := storedReader(t, fakeTerminalCodec(t))
	x.r.Machine = &session.Machine{Store: x.r.Store}
	first, _ := json.Marshal(firstInput{Principal: "owner", Text: "original", Key: "initial"})
	if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='creating',first_input=? WHERE id=1`, string(first)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(x.lv.dir, "not-created.jsonl")
	x.lv.files[path] = 0
	// No readiness event means no first input, even though the new source is
	// absent. These are fake-agent reports, not fabricated provider output.
	x.hooks(hookLine("early", `{"t":"nothing"}`))
	b := x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	f, err := x.r.commit(x.lv, b)
	if err != nil || f != nil {
		t.Fatalf("before ready: first=%+v err=%v", f, err)
	}
	x.lv.offset = b.offset
	x.lv.files = b.files
	calls := 0
	x.r.RevalidateInitial = func(context.Context, *store.Tx, int64) error {
		calls++
		return core.ErrForbidden
	}
	x.hooks(hookLine("ready", `{"t":"ready","session":"s"}`))
	b = x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	f, err = x.r.commit(x.lv, b)
	if err != nil || f != nil || calls != 1 {
		t.Fatalf("refused first=%+v err=%v revalidations=%d", f, err, calls)
	}
	var got string
	var turns int
	if err := x.r.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id=1`).Scan(&turns); err != nil {
		t.Fatal(err)
	}
	if got != string(first) || turns != 0 {
		t.Fatalf("refused input changed: first=%s turns=%d", got, turns)
	}
}
