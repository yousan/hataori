package report

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// appendBoundsText appends one eligible text event to thread 1.
func appendBoundsText(t *testing.T, st *store.Store, text string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"session": 1, "text": text, "final": true})
	if err := st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.Append(context.Background(), control.Event{Thread: 1, Kind: "text", Time: time.Now(), Data: b})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// summaryRecent runs Summarize and returns the recent-event lines its prompt
// carried, decoded from the prompt's JSON array.
func summaryRecent(t *testing.T, st *store.Store, pos uint64) []string {
	t.Helper()
	identity := func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "test-agent"} }
	var recent []string
	calls := 0
	_, err := Summarize(context.Background(), st.DB, 1, pos, identity, testIssueURL, func(_ context.Context, _, _, prompt string) (string, error) {
		calls++
		const marker = "\nRecent events (JSON data):\n"
		i := strings.LastIndex(prompt, marker)
		if i < 0 {
			t.Fatalf("prompt has no recent events: %s", prompt)
		}
		if err := json.Unmarshal([]byte(prompt[i+len(marker):]), &recent); err != nil {
			t.Fatalf("recent events are not a JSON array: %v", err)
		}
		return "summary", nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	return recent
}

// The prompt carries at most the 20 most recent eligible events up to the
// failure, oldest first (docs/report-summary.md).
func TestReportSummaryKeepsTwentyMostRecentOldestFirst(t *testing.T) {
	st := reportStore(t)
	for i := 0; i < 25; i++ {
		appendBoundsText(t, st, fmt.Sprintf("event-%02d", i))
	}
	pos := stateEvent(t, st, map[string]any{"session": 1, "from": "running", "to": "failed", "reason": "crashed"})
	appendBoundsText(t, st, "after-failure")

	var want []string
	for i := 6; i < 25; i++ {
		want = append(want, fmt.Sprintf("text: event-%02d", i))
	}
	want = append(want, "state: running -> failed: crashed")
	if got := summaryRecent(t, st, pos); !reflect.DeepEqual(got, want) {
		t.Fatalf("recent events:\n got %q\nwant %q", got, want)
	}
}

// The projected recent-event text stays within RecentLimit bytes when the
// eligible events exceed it, and keeps the newest events that fit.
func TestReportSummaryRecentTextWithinByteBudget(t *testing.T) {
	st := reportStore(t)
	const n = 19
	body := strings.Repeat("x", 1000)
	for i := 0; i < n; i++ {
		appendBoundsText(t, st, fmt.Sprintf("event-%02d-%s", i, body))
	}
	pos := stateEvent(t, st, map[string]any{"session": 1, "from": "running", "to": "failed", "reason": "crashed"})

	got := summaryRecent(t, st, pos)
	used := 0
	for _, line := range got {
		used += len(line)
	}
	if used > RecentLimit {
		t.Fatalf("recent text is %d bytes, limit %d", used, RecentLimit)
	}
	if len(got) == 0 || len(got) >= n+1 {
		t.Fatalf("budget did not select a strict, non-empty subset: %d of %d events", len(got), n+1)
	}
	if last := got[len(got)-1]; last != "state: running -> failed: crashed" {
		t.Fatalf("newest event was not kept last: %q", last)
	}
	if first := got[0]; !strings.HasPrefix(first, fmt.Sprintf("text: event-%02d-", n-(len(got)-1))) {
		t.Fatalf("budget did not keep the newest events: first=%.20q", first)
	}
}
