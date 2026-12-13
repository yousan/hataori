package main

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// Keep the existing assertion and timeout; observe only if it fails. Logf from
// the deferred observer survives Fatalf and appears without go test -v.
func quietHoursLampAssertion(t *testing.T, timeout time.Duration, ok func() bool, observe func() string) {
	t.Helper()
	passed := false
	defer func() {
		if !passed {
			t.Logf("quiet-hours lamp observation: %s", observe())
		}
	}()
	eventually(t, "the failed turn's lamp", timeout, ok)
	passed = true
}

// These are independent, best-effort reads, not an atomic runtime snapshot.
// Retain the last 16 lamps in order and the newest four turns. Only numeric
// identifiers, booleans and allowlisted states leave this test-local observer.
func quietHoursLampObservation(rt *reportTest, thread control.ThreadID, ref surface.MessageRef) string {
	const lampLimit = 16
	type turn struct {
		ID, Session int64
		Status      string
		Ended       bool
	}
	var out struct {
		Thread          control.ThreadID
		State           string
		Lamps           []string
		LampsOmitted    int
		Turns           []turn
		WakePos         int64
		WakeSendTo      sql.NullInt64
		ThreadReadError bool
		TurnReadError   bool
		WakeReadError   bool
	}
	out.Thread = thread
	lamps := lampsOn(rt.r.driver, ref)
	out.LampsOmitted = max(0, len(lamps)-lampLimit)
	for _, lamp := range lamps[out.LampsOmitted:] {
		name := "unknown"
		switch lamp {
		case surface.NoStatus:
			name = "none"
		case surface.Working:
			name = "working"
		case surface.Waiting:
			name = "waiting"
		case surface.Done:
			name = "done"
		case surface.Failed:
			name = "failed"
		}
		out.Lamps = append(out.Lamps, name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	var state string
	out.ThreadReadError = rt.db.QueryRowContext(ctx, `SELECT state FROM threads WHERE id = ?`, int64(thread)).Scan(&state) != nil
	out.State = quietHoursObservedState(state)
	rows, err := rt.db.QueryContext(ctx, `SELECT t.id, t.session_id, t.status, t.ended_at IS NOT NULL
		FROM turns t JOIN sessions s ON s.id = t.session_id WHERE s.thread_id = ? ORDER BY t.id DESC LIMIT 4`, int64(thread))
	if err != nil {
		out.TurnReadError = true
	} else {
		defer rows.Close()
		for rows.Next() {
			var v turn
			if rows.Scan(&v.ID, &v.Session, &v.Status, &v.Ended) != nil {
				out.TurnReadError = true
				break
			}
			v.Status = quietHoursObservedState(v.Status)
			out.Turns = append(out.Turns, v)
		}
		out.TurnReadError = out.TurnReadError || rows.Err() != nil
		rows.Close()
	}
	out.WakeReadError = rt.db.QueryRowContext(ctx, `SELECT pos, send_to FROM supervisor_wakes
		WHERE scope = (SELECT scope FROM threads WHERE id = ?)`, int64(thread)).Scan(&out.WakePos, &out.WakeSendTo) != nil
	return js(out)
}

func quietHoursObservedState(value string) string {
	switch value {
	case "", "creating", "idle", "running", "waiting", "asleep", "closed", "removed", "failed", "completion", "failure", "blocked":
		return value
	default:
		return "unknown"
	}
}

// The parent owns the fixture and its cleanup. The child only injects a failed
// assertion with the parent's bounded observation, and owns no agent processes.
// Check that the actual DB observation appears in ordinary non-verbose output.
func TestQuietHoursLampFailureDiagnostics(t *testing.T) {
	const child = "HATAORI_TEST_QUIET_LAMP_DIAGNOSTICS"
	const observation = "HATAORI_TEST_QUIET_LAMP_OBSERVATION"
	if os.Getenv(child) == "1" {
		quietHoursLampAssertion(t, 0, func() bool { return false }, func() string {
			return os.Getenv(observation)
		})
		return
	}
	rt := newReportTest(t, nil)
	// Hold the wake answer until both failed-turn lamps are pending, so the
	// outbox deterministically supersedes the unsent working lamp.
	held, release := make(chan struct{}, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	frontEnd := hooksAt(t, rt.r.root).frontEnd
	hooksAt(t, rt.r.root).frontEnd = func(fe *chat.FrontEnd) {
		frontEnd(fe)
		fe.Outbox.Hooks = reportPostHook(func(ctx context.Context, call control.HookCall) control.HookResult {
			if call.Text == "synthetic wake" {
				select {
				case held <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return control.HookResult{Text: call.Text}
		})
	}
	stop, owner, sv, conv := rt.started(t)
	defer stop()
	rt.wake(t, owner, sv, "synthetic wake")
	eventually(t, "the wake answer to hold the outbox", 15*time.Second, func() bool { return len(held) > 0 })
	failing := rt.r.driver.Inject(conv, fakesurface.Person(e2eOwner), "fail api_error")
	eventually(t, "both failed-turn lamps to queue", 15*time.Second, func() bool {
		var n int
		err := rt.db.QueryRow(`SELECT count(*) FROM chat_outbox WHERE client = ? AND channel = ? AND thread = ?
			AND json_extract(message, '$.op') = 'lamp' AND json_extract(message, '$.on.id') = ? AND state = 'pending'`,
			fakeSurface, conv.Channel, conv.Thread, failing.Ref.ID).Scan(&n)
		return err == nil && n == 2
	})
	unblock()
	eventually(t, "fixture lamps before injection", 15*time.Second, lampsAre(rt.r.driver, failing.Ref, failed))
	facts := quietHoursLampObservation(rt, sv.ID, failing.Ref)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestQuietHoursLampFailureDiagnostics$", "-test.timeout=45s")
	cmd.Env = append(os.Environ(), child+"=1", observation+"="+facts)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatal("diagnostic control exceeded its deadline")
	}
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("control must fail its assertion: %v", err)
	}
	for _, want := range []string{"timed out waiting for the failed turn's lamp", "quiet-hours lamp observation: " + facts, `"Lamps":["failed"]`, `"Thread":1`, `"Turns":[{"ID":`, `"Status":"failure"`, `"WakePos":`, `"ThreadReadError":false`, `"TurnReadError":false`, `"WakeReadError":false`} {
		if !strings.Contains(string(output), want) {
			t.Errorf("ordinary failure output lacks %s", want)
		}
	}
	if quietHoursObservedState("synthetic-private-message-or-path") != "unknown" {
		t.Fatal("observer did not redact an unknown state")
	}
}
