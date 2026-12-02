package report

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestReportSummaryOptInAndScrub(t *testing.T) {
	st := reportStore(t)
	ctx := context.Background()
	appendText := func(id control.ThreadID, text string) {
		b, _ := json.Marshal(map[string]any{"session": 1, "text": text, "final": true})
		if err := st.Update(ctx, func(tx *store.Tx) error {
			_, err := tx.Append(ctx, control.Event{Thread: id, Kind: "text", Time: time.Now(), Data: b})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	appendText(1, "earlier-context")
	if _, err := st.DB.Exec(`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope-marker','',1,1,'answer','{"text":"retry-answer-context"}')`); err != nil {
		t.Fatal(err)
	}
	pos := stateEvent(t, st, map[string]any{"session": 1, "from": "running", "to": "failed", "reason": "crashed", "detail": "never-read-detail"})
	appendText(1, "after-failure-excluded")
	calls := 0
	identity := func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "test-agent"} }
	if _, _, err := Load(ctx, st.DB, 1, identity, testIssueURL); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("plain draft ran an agent")
	}
	secrets := []string{"/fixture/private/file", "https://fixture.invalid/private", "person@fixture.invalid", "192.0.2.4", "123456789012345678", "fixture_secret_abcdefghijklmnopqrstuvwxyz"}
	d, err := Summarize(ctx, st.DB, 1, pos, identity, testIssueURL, func(_ context.Context, name, scope, prompt string) (string, error) {
		calls++
		if name != "test-agent" || scope != "scope-marker" || !strings.Contains(prompt, "earlier-context") || !strings.Contains(prompt, "retry-answer-context") || strings.Contains(prompt, "after-failure-excluded") || strings.Contains(prompt, "never-read-detail") {
			t.Fatalf("wrong context: %s", prompt)
		}
		return strings.Join(secrets, " "), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !strings.Contains(d.Markdown, "Optional agent summary") {
		t.Fatalf("calls=%d draft=%s", calls, d.Markdown)
	}
	for _, s := range secrets {
		if strings.Contains(d.Markdown, s) || strings.Contains(d.URL, s) {
			t.Fatalf("leaked %q", s)
		}
	}
	var state string
	st.DB.QueryRow(`SELECT state FROM threads WHERE id=1`).Scan(&state)
	if state != "failed" {
		t.Fatalf("changed failed thread: %s", state)
	}
}

func TestReportSummaryLongOutputMarked(t *testing.T) {
	d := WithSummary(Draft{Title: "test"}, strings.Repeat("字", 601), testIssueURL)
	s := strings.Split(d.Markdown, "```text\n")[1]
	s = strings.Split(s, "\n```")[0]
	if utf8.RuneCountInString(s) > SummaryLimit || !strings.Contains(s, "<truncated>") || strings.Contains(s, "字") {
		t.Fatalf("summary=%q", s)
	}
	d = WithSummary(Draft{}, strings.Repeat("字", 600), nil)
	if strings.Contains(d.Markdown, "<truncated>") {
		t.Fatal("600 characters were marked as oversized")
	}
}
