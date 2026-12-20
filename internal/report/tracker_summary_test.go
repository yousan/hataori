package report

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

func TestTrackerSummaryUsesOnlyDraftFacts(t *testing.T) {
	st := reportStore(t)
	if _, err := st.DB.Exec(`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope-marker','',1,1,'answer','{"text":"private conversation velvet otter"}')`); err != nil {
		t.Fatal(err)
	}
	pos := stateEvent(t, st, map[string]any{"session": 1, "from": "running", "to": "failed", "reason": "crashed", "detail": "private-detail"})
	identity := func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "test-agent"} }
	for _, choice := range []string{"operation-first", "cause-first", "velvet otter", "repository-marker", "cause-first\nprivate-detail"} {
		calls := 0
		d, err := SummarizeTracker(context.Background(), st.DB, 1, pos, identity, testIssueURL, func(_ context.Context, name, scope, prompt string) (string, error) {
			calls++
			if name != "test-agent" || scope != "scope-marker" {
				t.Error("lost local adapter selection")
			}
			for _, secret := range []string{"scope-marker", "key-marker", "title-marker", "repo-marker", "user-marker", "workspace-marker", "conversation-marker", "spec-marker", "velvet otter", "private-detail"} {
				if strings.Contains(prompt, secret) {
					t.Errorf("private input in tracker prompt: %s", secret)
				}
			}
			if !strings.Contains(prompt, "crashed") || !strings.Contains(prompt, "Operation:") || !strings.Contains(prompt, "State:") {
				t.Error("missing useful facts")
			}
			return choice, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if calls != 1 || d.Summary == "" || !strings.Contains(d.Summary, "crashed") {
			t.Fatal("missing summary turn or useful summary")
		}
		a, b := trackerPresentations(d)
		if choice == "operation-first" && d.Summary != a || choice == "cause-first" && d.Summary != b {
			t.Fatal("valid agent presentation ignored")
		}
		if choice != "operation-first" && choice != "cause-first" && !strings.HasPrefix(d.Summary, "Fact summary (agent prose not accepted):") {
			t.Fatal("fallback not disclosed")
		}
		body, err := Event(d, "fixture-fingerprint")
		if err != nil {
			t.Fatal(err)
		}
		var event TrackerEvent
		if err = json.Unmarshal(body, &event); err != nil {
			t.Fatal(err)
		}
		if event.Extra.Summary != d.Summary {
			t.Fatal("outbound boundary changed validated summary")
		}
	}
}

func TestTrackerSummaryClosedOutputLanguage(t *testing.T) {
	d := Build(Failure{Operation: "start", From: "creating", Reason: "crashed", At: time.Now()}, agent.ReportIdentity{Name: "fake"}, nil)
	expected := TrackerSummary(d, "untrusted prose")
	// This holds for arbitrary prose and encodings, not a private-marker list.
	for _, raw := range []string{"Alice", "velvet otter", "<redacted> Alice", "\u200bsecret", "Zm9v", strings.Repeat("x", 20000), "{\"summary\":\"Alice\"}"} {
		if got := TrackerSummary(d, raw); got != expected {
			t.Fatalf("untrusted output affected facts: %q", got)
		}
	}
	other := Build(Failure{Operation: "resume", From: "asleep", Reason: "login", At: time.Now()}, agent.ReportIdentity{Name: "fake"}, nil)
	if TrackerSummary(other, "untrusted prose") == expected {
		t.Fatal("summary is a constant placeholder")
	}
	if !strings.Contains(expected, "start") || !strings.Contains(expected, "creating") || !strings.Contains(expected, "crashed") {
		t.Fatal("failure facts omitted")
	}
}

func TestTrackerSummaryForRendersChoiceFromSentFacts(t *testing.T) {
	fresh := Build(Failure{Operation: "resume", From: "creating", Reason: "crashed", At: time.Now()}, agent.ReportIdentity{Name: "fake"}, nil)
	sent := fresh
	sent.Reason = "<redacted>"
	operation, cause := trackerPresentations(fresh)
	sentOperation, sentCause := trackerPresentations(sent)
	for _, tc := range []struct{ summary, want string }{
		{operation, sentOperation},
		{cause, sentCause},
		{sentCause, sentCause},
		{TrackerSummary(fresh, "velvet otter"), TrackerSummary(sent, "velvet otter")},
		{"Reported cause: private-reason. " + operation, TrackerSummary(sent, "velvet otter")},
	} {
		summarized := fresh
		summarized.Summary = tc.summary
		if got := TrackerSummaryFor(sent, summarized); got != tc.want {
			t.Errorf("TrackerSummaryFor(%q) = %q, want %q", tc.summary, got, tc.want)
		}
	}
}
