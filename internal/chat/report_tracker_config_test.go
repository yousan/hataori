package chat

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestTrackerGroupedPreviewMatchesSentFacts(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			f, capture, _ := trackerFront(t)
			load := f.fe.ReportDraft
			latest := false
			f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
				d, at, err := load(ctx, id, pos)
				d.Markdown = strings.Replace(d.Markdown, "CLI version: "+d.CLIVersion, "CLI version: 1.2.3", 1)
				d.CLIVersion = "1.2.3"
				if latest {
					d.Title, d.Operation, d.State, d.CLIVersion = "Thread failure during resume", "resume", "asleep → failed", "9.9.9"
					d.Markdown = strings.Replace(d.Markdown, "CLI version: 1.2.3", "CLI version: 9.9.9", 1)
					d.Markdown = strings.ReplaceAll(d.Markdown, "Operation: start", "Operation: resume")
					d.Markdown = strings.ReplaceAll(d.Markdown, "State: creating", "State: asleep")
				}
				return d, at, err
			}
			first := reportFailure(t, f, "first", "crashed")
			offer(t, f, first)
			latest = true
			offer(t, f, reportFailure(t, f, "second", "crashed"))
			if legacy {
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_failures SET draft=''; UPDATE report_offers SET report_revision=report_revision+1`); err != nil {
					t.Fatal(err)
				}
				// The current loader still reconstructs the first failure's operation.
				f.fe.ReportDraft = load
				flushTracker(t, f)
			}
			_, preview := trackerMessageAt(t, f, 0)
			if !strings.Contains(preview.Text, "Operation: start") || strings.Contains(preview.Text, "Operation: resume") {
				t.Fatalf("preview does not show first failure: %s", preview.Text)
			}
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send"))
			events := capture.events()
			if len(events) != 1 {
				t.Fatalf("events=%d", len(events))
			}
			var event report.TrackerEvent
			if err := json.Unmarshal([]byte(events[0]), &event); err != nil {
				t.Fatal(err)
			}
			if event.Tags.Operation != "start" || event.Extra.State != "creating → failed" || !strings.Contains(preview.Text, "CLI version: "+event.Tags.CLIVersion) {
				t.Fatalf("preview and event differ: %s\n%s", preview.Text, events[0])
			}
			if legacy && (event.Tags.CLIVersion != "unknown" || event.Tags.OS != "unknown" || event.Tags.Architecture != "unknown") {
				t.Fatal("legacy group attributed later metadata to first failure")
			}
		})
	}
}

func TestTrackerAutomaticSkipsStoppedOffer(t *testing.T) {
	f, capture, calls := trackerFront(t)
	offer(t, f, reportFailure(t, f, "first", "crashed"))
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
	summary := f.fe.ReportSummary
	f.fe.ReportSummary = nil
	offer(t, f, reportFailure(t, f, "second", "timeout"))
	var id int64
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT max(id) FROM report_offers`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET stopped=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	f.fe.ReportSummary = summary
	if err := f.fe.automaticReports(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Claim must recheck too, if the notice stops after candidate selection.
	if err := f.fe.chooseReportSend(context.Background(), id, "auto", 0); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("stopped automatic offer was summarized or sent")
	}
}

func TestTrackerRejectsChoiceAfterOlderGroupedFailure(t *testing.T) {
	f, capture, calls := trackerFront(t)
	older := reportFailure(t, f, "older", "crashed")
	newer := reportFailure(t, f, "newer", "crashed")
	// Another front end can observe the newer event before its older peer.
	offer(t, f, newer)
	selection := trackerChoice(t, f, 0, "Summarize and send (always)")
	if err := f.fe.reportEvent(context.Background(), older); err != nil {
		t.Fatal(err)
	}
	pressTracker(t, f, selection)
	if calls.Load() != 0 || len(capture.events()) != 0 {
		t.Fatal("stale preview authorized a different failure")
	}
	var grants int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_sharing`).Scan(&grants); err != nil || grants != 0 {
		t.Fatalf("stale preview granted automatic sharing: %d, %v", grants, err)
	}
	// A fresh choice for the now-displayed earlier failure can send normally.
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send"))
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("fresh preview could not authorize the report")
	}
}
