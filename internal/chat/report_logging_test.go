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
	"time"

	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// These are normalized failure-policy tests, not captured provider output.
func TestReportOfferLogsDeliveryCause(t *testing.T) {
	for _, cause := range []error{
		errors.New("private-error-marker: delivery unavailable"),
		fmt.Errorf("private-error-marker: driver refused: %w", surface.ErrRefused),
	} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := reportFront(t)
			load := f.fe.ReportDraft
			f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
				d, p, err := load(ctx, id, pos)
				d.Markdown = "private-draft-marker"
				d.URL = "https://example.invalid/private-link-marker"
				return d, p, err
			}
			e := reportFailure(t, f, "logging", "crashed")
			if err := f.fe.reportEvent(context.Background(), e); err != nil {
				t.Fatal(err)
			}
			f.driver.Fail(fake.OpPost, 1, cause)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var log bytes.Buffer
			// End the loop after its first warning, including on the old logger.
			f.fe.Log = slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.MessageKey {
					cancel()
				}
				return a
			}}))
			f.fe.runReportOffers(ctx)
			var record map[string]any
			if err := json.Unmarshal(log.Bytes(), &record); err != nil {
				t.Fatal(err)
			}
			if record["level"] != "WARN" || record["msg"] != "report offer delivery incomplete" || record["err"] != cause.Error() {
				t.Fatalf("delivery cause missing: %s", &log)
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
					t.Errorf("private report content logged: %q", marker)
				}
			}
			var stopped, attempted int
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT stopped,attempted FROM report_offers`).Scan(&stopped, &attempted); err != nil {
				t.Fatal(err)
			}
			if attempted != 1 || (stopped == 1) != errors.Is(cause, surface.ErrRefused) {
				t.Fatalf("delivery policy changed: stopped=%d attempted=%d", stopped, attempted)
			}
		})
	}
}

func TestReportOfferCancellationDoesNotWarn(t *testing.T) {
	f := reportFront(t)
	var log bytes.Buffer
	f.fe.Log = slog.New(slog.NewJSONHandler(&log, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.fe.runReportOffers(ctx)
	if log.Len() != 0 {
		t.Fatalf("cancellation warned: %s", &log)
	}
}
