package report

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

var summaryTurnCause = errors.New("summary-turn-cause-marker")

// This injects normalized turn policy inputs, not captured agent output.
func failedSummaryTurn(t *testing.T) (Draft, error) {
	t.Helper()
	st := reportStore(t)
	if _, err := st.DB.Exec(`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope-marker','',1,1,'input','{"text":"private-prompt-marker"}')`); err != nil {
		t.Fatal(err)
	}
	pos := stateEvent(t, st, map[string]any{"session": 1, "from": "running", "to": "failed", "reason": "crashed"})
	calls := 0
	d, err := Summarize(context.Background(), st.DB, 1, pos,
		func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "test-agent"} }, testIssueURL,
		func(_ context.Context, name, scope, prompt string) (string, error) {
			calls++
			if name != "test-agent" || scope != "scope-marker" || !strings.Contains(prompt, "private-prompt-marker") {
				t.Fatal("summary turn did not receive the intended private context")
			}
			return "private-raw-output-marker", summaryTurnCause
		})
	if calls != 1 {
		t.Fatalf("turn calls=%d", calls)
	}
	return d, err
}

func TestSummaryTurnFailurePreservesCause(t *testing.T) {
	_, err := failedSummaryTurn(t)
	if !errors.Is(err, summaryTurnCause) {
		t.Fatalf("summary turn cause lost: %v", err)
	}
	if !strings.Contains(err.Error(), "report summary turn failed; no report was submitted") {
		t.Fatalf("failure context lost: %v", err)
	}
}

func TestSummaryTurnFailureReturnsNoPrivateOutput(t *testing.T) {
	d, err := failedSummaryTurn(t)
	if err == nil || d != (Draft{}) {
		t.Fatalf("failed turn returned a successful draft: draft=%+v err=%v", d, err)
	}
	for _, marker := range []string{"private-prompt-marker", "private-raw-output-marker"} {
		if strings.Contains(err.Error(), marker) {
			t.Errorf("summary error includes %q", marker)
		}
	}
}
