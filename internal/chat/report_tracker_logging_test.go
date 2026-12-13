package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/report"
)

// This exercises normalized failure policy, not captured provider output.
func TestTrackerSendLogsSummaryFailureCause(t *testing.T) {
	cause := errors.New("private-error-marker: step refused")
	for _, tc := range []struct {
		name    string
		summary error
		draft   error
		shift   uint64
		event   error
		message string
		err     string
	}{
		{name: "summary", summary: cause, message: "report tracker summary failed", err: cause.Error()},
		{name: "draft", draft: cause, message: "report tracker draft failed", err: cause.Error()},
		{name: "position", shift: 1, message: "report tracker draft position mismatch", err: "draft is for event %d, the failure is event %d"},
		{name: "event", event: cause, message: "report tracker event failed", err: cause.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, capture, _ := trackerFront(t)
			e := reportFailure(t, f, "tracker-logging-"+tc.name, "crashed")
			offer(t, f, e)
			s := trackerChoice(t, f, 0, "Summarize and send")

			load := f.fe.ReportDraft
			f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
				d, _, err := load(ctx, id, pos)
				if err != nil {
					t.Fatal(err)
				}
				d.Markdown = "private-draft-marker"
				d.URL = "https://example.invalid/private-link-marker"
				d.Title = "private-prompt-marker"
				d.Summary = "private-summary-marker"
				return d, tc.summary
			}
			var failurePos uint64
			f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
				d, p, err := load(ctx, id, pos)
				failurePos = p
				d.Markdown = "private-draft-marker"
				d.URL = "https://example.invalid/private-link-marker"
				if tc.draft != nil {
					return report.Draft{Markdown: "private-draft-marker"}, p, tc.draft
				}
				return d, p + tc.shift, err
			}
			if tc.event != nil {
				t.Cleanup(func() { reportTrackerEvent = report.Event })
				reportTrackerEvent = func(d report.Draft, fingerprint string) ([]byte, error) {
					return []byte(d.Summary + d.Markdown), tc.event
				}
			}
			var log bytes.Buffer
			f.fe.Log = slog.New(slog.NewJSONHandler(&log, nil))
			pressTracker(t, f, s)

			want := tc.err
			if tc.shift != 0 {
				want = fmt.Sprintf(want, failurePos+tc.shift, failurePos)
			}
			var record map[string]any
			if err := json.Unmarshal(log.Bytes(), &record); err != nil {
				t.Fatalf("missing single structured warning: %v; log=%s", err, &log)
			}
			if record["level"] != "WARN" || record["msg"] != tc.message || record["err"] != want {
				t.Fatalf("wrong failure log: %s", &log)
			}
			for key := range record {
				switch key {
				case "time", "level", "msg", "err":
				default:
					t.Errorf("unexpected log field %q", key)
				}
			}
			for _, marker := range []string{"private-draft-marker", "private-link-marker", "private-prompt-marker", "private-summary-marker", "private-conversation-marker"} {
				if strings.Contains(log.String(), marker) {
					t.Errorf("report content entered log: %s", marker)
				}
			}

			var state string
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM report_sends`).Scan(&state); err != nil {
				t.Fatal(err)
			}
			_, m := f.dmPosts()
			if state != "summary_failed" || len(capture.events()) != 0 || strings.Contains(m.Text, "private-") || !strings.Contains(m.Text, "summary could not be completed") {
				t.Fatalf("failure outcome changed: state=%q events=%d text=%q", state, len(capture.events()), m.Text)
			}
		})
	}
}
