package runner

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A session that cannot resume, when no number for its new session is free
// of leftover attachment state (#1508), still stores its failure, once: the
// thread is told why no new session started, and the step is not retried
// (#1876).
func TestCannotResumeWithNoFreeSessionNumberFailsOnce(t *testing.T) {
	conv := t.TempDir()
	f := newFixture(t, options{idlePeriod: 300 * time.Millisecond, conversations: conv})
	f.start("reply hello")
	waitFor(t, "asleep", 15*time.Second, func() bool { return sessionState(t, f.st, 1) == "asleep" })
	waitFor(t, "the agent's end", 15*time.Second, func() bool { return !agentAlive(t, f.root, 1) })
	files, _ := filepath.Glob(filepath.Join(conv, "*"))
	for _, p := range files {
		os.Remove(p) // the agent's own retention removed it
	}
	// Every number a new session could get is taken by attachment state
	// that no session row holds.
	for id := 2; id < 2+128; id++ {
		dir := filepath.Join(f.root, "state", "sessions", strconv.Itoa(id), "attachments")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "leftover"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	send(t, owner(f.core), thread, "m2", "reply anew")
	waitFor(t, "the old session's failure", 15*time.Second, func() bool { return sessionState(t, f.st, 1) == "failed" })
	time.Sleep(2 * time.Second) // a step that failed would be retried now
	if n := strings.Count(f.log.String(), "msg=commit "); n > 1 {
		t.Fatalf("commit failed %d times\n%s", n, f.log.String())
	}
	var sessions int
	if err := f.st.DB.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("sessions: %d, %v", sessions, err)
	}
	if got := f.eventData("session_replaced"); len(got) != 0 {
		t.Fatalf("session_replaced events: %v", got)
	}
	var failed []map[string]any
	for _, d := range f.eventData("state") {
		if d["session"] == 1.0 && d["to"] == "failed" {
			failed = append(failed, d)
		}
	}
	if len(failed) != 1 || failed[0]["from"] != "creating" || failed[0]["reason"] != "cannot resume" || failed[0]["detail"] != noReplacementDetail {
		t.Fatalf("the old session's failures: %v", failed)
	}
	var state string
	if err := f.st.DB.QueryRow(`SELECT state FROM threads WHERE id = 1`).Scan(&state); err != nil || state != "failed" {
		t.Fatalf("thread state %q, %v", state, err)
	}
}
