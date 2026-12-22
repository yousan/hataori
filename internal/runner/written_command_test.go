package runner

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/store"
)

func writtenCommandFixture(t *testing.T) (*Runner, *live, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	t.Cleanup(func() { r.Store.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id,scope,key,started_by,state,created_at,updated_at) VALUES (1,'s','t','owner','running',0,0)`,
		`INSERT INTO sessions (id,thread_id,agent,state,created_at,updated_at,first_input) VALUES (1,1,'test','running',0,0,'{"text":"initial","sent":true}')`,
		`INSERT INTO pending_inputs (id,session_id,data,context) VALUES (10,1,'{"text":"original follow-up"}','context '),(11,1,'{"text":"legacy"}','')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return r, &live{id: 1, dir: filepath.Join(root, "no-host")}, root
}

// This is a storage/runner test, not provider response decoding. Deliberately
// opaque bytes verify that core never interprets or normalizes a command.
func TestWrittenCommandSurvivesDurableReconnect(t *testing.T) {
	r, lv, root := writtenCommandFixture(t)
	commands := map[string][][]byte{
		firstInputID: {[]byte("first\x00command\n")},
		"10":         {[]byte("steer\xffidentity\n"), []byte("second part\n")},
	}
	a := agent.Actions{Inputs: []string{firstInputID, "10", "11"}, Write: commands["10"], InputCommands: commands}
	// act reaches the absent holder only after persisting the write intent.
	if err := r.act(lv, a); err == nil {
		t.Fatal("expected absent holder")
	}
	if err := r.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	r.Store = st
	c := &handed{got: map[string]agent.Input{}}
	lv = &live{id: 1, codec: c}
	r.handOverWritten(lv)
	for id, want := range commands {
		in, ok := c.got[id]
		if !ok || !in.Written || !reflect.DeepEqual(in.Command, want) {
			t.Fatalf("reconnected %s: %+v; want exact command %q", id, in, want)
		}
	}
	if in := c.got["10"]; in.ID != "10" || in.Text != "context original follow-up" {
		t.Fatalf("changed original identity/text: %+v", in)
	}
	if in, ok := c.got["11"]; !ok || !in.Written || in.Command != nil {
		t.Fatalf("legacy write acquired correlation: %+v", in)
	}
	// A definitely unsent action clears its identity, and a later attempt
	// cannot accidentally inherit it when the adapter records no command.
	r.unmarkWritten(lv, a.Inputs)
	if err := r.markWritten(lv, a.Inputs, nil); err != nil {
		t.Fatal(err)
	}
	c.got = map[string]agent.Input{}
	r.handOverWritten(lv)
	for _, id := range a.Inputs {
		if in, ok := c.got[id]; !ok || in.Command != nil {
			t.Fatalf("rewritten input %s retained old correlation: %+v", id, in)
		}
	}
}

func TestWrittenCommandAndMarkerCommitAtomically(t *testing.T) {
	r, lv, _ := writtenCommandFixture(t)
	// Fail a later row after the first input and first pending row have been
	// updated. All three must roll back, including their command correlation.
	if _, err := r.Store.DB.Exec(`CREATE TRIGGER reject_written_command BEFORE UPDATE OF written_command ON pending_inputs WHEN NEW.id=11 BEGIN SELECT RAISE(ABORT,'injected storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	a := agent.Actions{Inputs: []string{firstInputID, "10", "11"}, InputCommands: map[string][][]byte{
		firstInputID: {[]byte("initial")}, "10": {[]byte("follow-up")}, "11": {[]byte("later")},
	}}
	if err := r.markWrittenActions(lv, a); err == nil {
		t.Fatal("expected injected transaction failure")
	}
	var n int
	if err := r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE written!=0 OR written_command IS NOT NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial pending intent: count=%d err=%v", n, err)
	}
	if err := r.Store.DB.QueryRow(`SELECT count(*) FROM sessions WHERE json_extract(first_input,'$.written')=1 OR json_extract(first_input,'$.written_command') IS NOT NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial initial intent: count=%d err=%v", n, err)
	}
}

func TestWrittenCommandCorruptionPreventsPartialHandoff(t *testing.T) {
	r, lv, _ := writtenCommandFixture(t)
	if err := r.markWritten(lv, []string{firstInputID, "10", "11"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.DB.Exec(`UPDATE pending_inputs SET written_command='invalid JSON' WHERE id=11`); err != nil {
		t.Fatal(err)
	}
	c := &handed{got: map[string]agent.Input{}}
	lv.codec = c
	r.handOverWritten(lv)
	if len(c.got) != 0 || lv.readErr == nil || !lv.warmPending {
		t.Fatalf("invalid evidence permitted partial restoration: inputs=%v error=%v warm=%v", c.got, lv.readErr, lv.warmPending)
	}
}

func TestWrittenCommandFallbackGetsNewDeliveryBudget(t *testing.T) {
	r, lv, _ := writtenCommandFixture(t)
	a := agent.Actions{Inputs: []string{firstInputID, "10"}, InputCommands: map[string][][]byte{
		firstInputID: {[]byte("first steer")}, "10": {[]byte("later steer")},
	}}
	if err := r.markWrittenActions(lv, a); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE sessions SET first_input=json_set(first_input,'$.written_at',1000) WHERE id=1`,
		`UPDATE pending_inputs SET written_at=1000 WHERE id=10`,
	} {
		if _, err := r.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[string]int64 {
		t.Helper()
		ins, err := r.writtenInputs(lv)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int64{}
		for _, in := range ins {
			out[in.ID] = in.WrittenAt.UnixMilli()
		}
		return out
	}
	if err := r.markWrittenActions(lv, a); err != nil {
		t.Fatal(err)
	}
	for id, at := range read() {
		if at != 1000 {
			t.Fatalf("same attempt reset %s's budget: %d", id, at)
		}
	}
	a.InputCommands = nil // the rejected steer is replaced by a fallback turn
	if err := r.markWrittenActions(lv, a); err != nil {
		t.Fatal(err)
	}
	fallback := read()
	for id, at := range fallback {
		if at <= 1000 {
			t.Fatalf("fallback inherited %s's expired steer budget", id)
		}
	}
	if err := r.markWrittenActions(lv, a); err != nil {
		t.Fatal(err)
	}
	if got := read(); !reflect.DeepEqual(got, fallback) {
		t.Fatalf("same fallback reset its budget: %v -> %v", fallback, got)
	}
}
