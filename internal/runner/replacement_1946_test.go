package runner

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The session that replaces one whose agent cannot resume does not get a
// number whose attachment area holds state another scope left (#1508,
// #1946).
func TestCannotResumeReplacementSkipsOccupiedAttachmentNumber(t *testing.T) {
	conv := t.TempDir()
	f := newFixture(t, options{idlePeriod: 300 * time.Millisecond, conversations: conv})
	f.start("reply hello")
	waitFor(t, "asleep", 15*time.Second, func() bool { return sessionState(t, f.st, 1) == "asleep" })
	waitFor(t, "the agent's end", 15*time.Second, func() bool { return !agentAlive(t, f.root, 1) })
	files, _ := filepath.Glob(filepath.Join(conv, "*"))
	for _, p := range files {
		os.Remove(p) // the agent's own retention removed it
	}
	// The number the new session would get holds one retained entry.
	var occupied int64
	if err := f.st.DB.QueryRow(`SELECT max(id) + 1 FROM sessions`).Scan(&occupied); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.root, "state", "sessions", "2", "attachments")
	if occupied != 2 {
		t.Fatalf("next session number %d, want 2", occupied)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "unknown")
	const retained = "another scope's retained work"
	if err := os.WriteFile(path, []byte(retained), 0o600); err != nil {
		t.Fatal(err)
	}

	send(t, owner(f.core), thread, "m2", "reply anew")
	waitFor(t, "the new session", 15*time.Second, f.has("session_replaced", 1))
	got := f.eventData("session_replaced")
	if len(got) != 1 || got[0]["reason"] != "cannot resume" {
		t.Fatalf("session_replaced events: %v", got)
	}
	if n, _ := got[0]["new_session"].(float64); n == 0 || int64(n) == occupied {
		t.Fatalf("new session %v, occupied %d", got[0]["new_session"], occupied)
	}
	var rows int
	if err := f.st.DB.QueryRow(`SELECT count(*) FROM sessions WHERE id = ?`, occupied).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("a session holds the occupied number: %d %v", rows, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("attachment area changed: %v %v", entries, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != retained {
		t.Fatalf("retained entry changed: %q %v", b, err)
	}
}
