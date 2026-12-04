package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type summaryReplyDriver struct {
	surface.Driver
	cause    error
	messages []surface.Message
}

func (d *summaryReplyDriver) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	d.messages = append(d.messages, m)
	if d.cause != nil {
		return surface.MessageRef{}, d.cause
	}
	return d.Driver.Post(ctx, conv, key, m)
}

// This exercises normalized failure policy, not captured provider output.
func TestReportSummaryLogsFailureCauses(t *testing.T) {
	generationCause := errors.New("private-error-marker: generation refused")
	deliveryCause := errors.New("private-error-marker: reply refused")
	for _, tc := range []struct {
		name       string
		generation error
		delivery   error
		message    string
		cause      error
	}{
		{"generation", generationCause, nil, "requested report summary failed", generationCause},
		{"delivery", nil, deliveryCause, "requested report summary delivery failed", deliveryCause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := reportFront(t)
			calls := 0
			f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
				calls++
				return report.Draft{Markdown: "private-draft-marker", URL: "https://example.invalid/private-link-marker"}, tc.generation
			}
			e := reportFailure(t, f, "summary-logging", "crashed")
			offer(t, f, e)
			posts, m := f.dmPosts()
			s := surface.Selection{Author: fake.Person(owner), Ref: posts[0].Ref, Token: m.Choices[0].Token}
			driver := &summaryReplyDriver{Driver: f.driver, cause: tc.delivery}
			f.fe.Driver = driver
			var log bytes.Buffer
			f.fe.Log = slog.New(slog.NewJSONHandler(&log, nil))
			token := strings.TrimPrefix(s.Token, reportSummaryToken)
			f.fe.pressReportSummary(s, token)
			f.fe.pressReportSummary(s, token)
			fresh := &FrontEnd{Name: f.fe.Name, Driver: driver, Outbox: f.fe.Outbox, People: f.fe.People, ReportDraft: f.fe.ReportDraft, ReportSummary: f.fe.ReportSummary, Log: f.fe.Log}
			fresh.pressReportSummary(s, token)
			if calls != 1 || len(driver.messages) != 1 {
				t.Fatalf("generation calls=%d reply attempts=%d", calls, len(driver.messages))
			}
			reply := driver.messages[0]
			if strings.Contains(reply.Text, "private-error-marker") {
				t.Fatalf("private error reached owner: %+v", reply)
			}
			if tc.generation != nil {
				want := "The report summary could not be completed. Nothing was submitted. To explicitly try again, use hataori report THREAD --summary with the thread number from the offer."
				if reply.Text != want || len(reply.Links) != 0 || len(reply.Choices) != 0 {
					t.Fatalf("failure reply changed: %+v", reply)
				}
			}
			var record map[string]any
			if err := json.Unmarshal(log.Bytes(), &record); err != nil {
				t.Fatalf("missing single structured warning: %v; log=%s", err, &log)
			}
			if record["level"] != "WARN" || record["msg"] != tc.message || record["err"] != tc.cause.Error() {
				t.Fatalf("wrong failure log: %s", &log)
			}
			for key := range record {
				switch key {
				case "time", "level", "msg", "err":
				default:
					t.Errorf("unexpected log field %q", key)
				}
			}
			for _, marker := range []string{"private-draft-marker", "private-link-marker", "private-conversation-marker"} {
				if strings.Contains(log.String(), marker) {
					t.Errorf("report content entered log: %s", marker)
				}
			}
		})
	}
}
