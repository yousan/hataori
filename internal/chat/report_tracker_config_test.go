package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/report"
)

func TestTrackerPreservesOfferedFactsAcrossUpgrade(t *testing.T) {
	for _, mode := range []string{"snapshot", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			f, capture, _ := trackerFront(t)
			load := f.fe.ReportDraft
			version := "1.0.0"
			f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
				d, at, err := load(ctx, id, pos)
				d.Markdown = strings.Replace(d.Markdown, "- Hataori: "+d.Version, "- Hataori: "+version, 1)
				d.Markdown = strings.Replace(d.Markdown, "- CLI version: "+d.CLIVersion, "- CLI version: "+version, 1)
				d.Version, d.CLIVersion = version, version
				return d, at, err
			}
			first := reportFailure(t, f, "first", "crashed")
			expected, _, err := f.fe.ReportDraft(context.Background(), int64(first.Thread), first.Pos)
			if err != nil {
				t.Fatal(err)
			}
			offer(t, f, first)
			var fingerprint string
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT fingerprint FROM report_offers`).Scan(&fingerprint); err != nil {
				t.Fatal(err)
			}
			if mode == "legacy" {
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_failures SET draft=''`); err != nil {
					t.Fatal(err)
				}
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET message=json_remove(message,'$.Draft.OS','$.Draft.Architecture','$.Draft.CLIVersion','$.Draft.Operation','$.Draft.State','$.Draft.Date','$.Draft.Summary')`); err != nil {
					t.Fatal(err)
				}
			}
			restartConsentFront(t, f, f.fe.People, "chat")
			version = "2.0.0"
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send"))
			events := capture.events()
			if len(events) != 1 {
				t.Fatalf("sends=%d", len(events))
			}
			var event report.TrackerEvent
			if err := json.Unmarshal([]byte(events[0]), &event); err != nil {
				t.Fatal(err)
			}
			if event.Tags.Version != expected.Version || event.Tags.CLIVersion != expected.CLIVersion || event.Message != expected.Title+"\n"+expected.Reason || len(event.Fingerprint) != 1 || event.Fingerprint[0] != fingerprint {
				t.Fatalf("upgrade replaced offered facts: %s", events[0])
			}
		})
	}
}

func TestTrackerConfigurationPreservesReceipt(t *testing.T) {
	for _, mode := range []string{"disable", "replace"} {
		t.Run(mode, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			host := f.fe.ReportTracker.Host()
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
			events := capture.events()
			if len(events) != 1 {
				t.Fatal("initial event missing")
			}
			restartConsentFront(t, f, f.fe.People, "chat")
			f.fe.ReportTracker = nil
			if mode == "replace" {
				var err error
				f.fe.ReportTracker, err = report.NewTracker("https://other-key@different.invalid/2")
				if err != nil {
					t.Fatal(err)
				}
			}
			flushTracker(t, f)
			// A subsequent count edit must preserve the historical receipt too.
			offer(t, f, reportFailure(t, f, "second", "crashed"))
			_, m := recipientOffer(t, f, owner)
			if !strings.Contains(m.Text, "Sent to "+host) || !strings.Contains(m.Text, events[0]) || len(m.Choices) != 0 {
				t.Fatalf("historical receipt lost: choices=%d text=%s", len(m.Choices), m.Text)
			}
			if calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatal("configuration change repeated a completed report")
			}
		})
	}
}

func TestTrackerConfigurationRefreshesExistingOffer(t *testing.T) {
	for _, mode := range []string{"enable", "disable", "replace", "privacy-note"} {
		t.Run(mode, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			original := f.fe.ReportTracker
			if mode == "enable" {
				f.fe.ReportTracker = nil
			}
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			ref, _ := recipientOffer(t, f, owner)
			restartConsentFront(t, f, f.fe.People, "chat")
			want := "Destination: " + original.Host()
			choices := 3
			switch mode {
			case "enable":
				f.fe.ReportTracker = original
			case "disable":
				f.fe.ReportTracker = nil
				want, choices = "Request agent summary", 1
			case "replace":
				var err error
				f.fe.ReportTracker, err = report.NewTracker("https://other-key@different.invalid/2")
				if err != nil {
					t.Fatal(err)
				}
				want = "Destination: different.invalid"
			case "privacy-note":
				f.fe.ReportPrivacyNote = "Updated retention notice"
				want = f.fe.ReportPrivacyNote
			}
			flushTracker(t, f)
			afterRef, m := recipientOffer(t, f, owner)
			if afterRef != ref || len(m.Choices) != choices {
				t.Fatalf("existing offer not refreshed: choices=%d text=%s", len(m.Choices), m.Text)
			}
			if mode == "disable" {
				if m.Choices[0].Label != want || strings.Contains(m.Text, "Destination:") {
					t.Fatal("disabled tracker still displayed")
				}
			} else if !strings.Contains(m.Text, want) {
				t.Fatalf("new notice missing: %s", m.Text)
			}
			if calls.Load() != 0 || len(capture.events()) != 0 {
				t.Fatal("configuration change summarized or sent without consent")
			}
		})
	}
}
