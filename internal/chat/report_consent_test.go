package chat

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func consentPeople(t *testing.T, named bool, id string) *people.Directory {
	t.Helper()
	config := fmt.Sprintf(`{"owner":%q,"trigger":"!go","idle":"30m","drivers":{"chat":{}}}`, id)
	if named {
		config = fmt.Sprintf(`{"owner":"maintainer","trigger":"!go","idle":"30m","drivers":{"chat":{}},"people":[{"name":"maintainer","ids":[%q]}]}`, "chat:"+id)
	}
	c, err := instance.ParseConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	return c.People
}

// Reopen only this fixture's database and construct a fresh front end. No
// in-memory sharing state or original store connection survives this restart.
func restartConsentFront(t *testing.T, f *front, d *people.Directory, client string) {
	t.Helper()
	old := f.fe
	var seq int
	var name, path string
	if err := old.Outbox.Store.DB.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	if err := old.Outbox.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), filepath.Dir(filepath.Dir(path)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.fe = &FrontEnd{Name: client, Driver: f.driver, Outbox: &Outbox{Store: st, Client: client, Driver: f.driver, Log: old.Log}, People: d, Scopes: old.Scopes, ReportDraft: old.ReportDraft, ReportSummary: old.ReportSummary, ReportTracker: old.ReportTracker, Log: old.Log}
}

func recipientOffer(t *testing.T, f *front, id string) (surface.MessageRef, surface.Message) {
	t.Helper()
	conv, err := f.driver.OpenDirect(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var ref surface.MessageRef
	var m surface.Message
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpPost {
			ref, m = c.Ref, c.Message
		}
		if c.Op == fake.OpEdit && c.Ref == ref {
			m = c.Message
		}
	}
	if ref.ID == "" {
		t.Fatal("missing recipient offer")
	}
	return ref, m
}

func TestTrackerConsentOwnerReplacementRestart(t *testing.T) {
	for _, named := range []bool{false, true} {
		t.Run(fmt.Sprint(named), func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			f.fe.People = consentPeople(t, named, owner)
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
			if calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatal("initial consent missing")
			}
			restartConsentFront(t, f, consentPeople(t, named, "replacement-owner"), "chat")
			offer(t, f, reportFailure(t, f, "replacement", "login"))
			flushTracker(t, f)
			ref, m := recipientOffer(t, f, "replacement-owner")
			if len(m.Choices) != 3 || strings.Contains(m.Text, "Automatic report pending") {
				t.Fatalf("replacement inherited automatic state: choices=%d summaries=%d sends=%d", len(m.Choices), calls.Load(), len(capture.events()))
			}
			if calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatal("replacement spent quota or sent without consent")
			}
			// Even a direct automatic claim must reject the inherited row.
			var id int64
			f.fe.Outbox.Store.DB.QueryRow(`SELECT max(id) FROM report_offers`).Scan(&id)
			if err := f.fe.chooseReportSend(context.Background(), id, "auto", 0); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatal("claim trusted reusable owner name")
			}
			for _, c := range m.Choices {
				if c.Label == "Summarize and send (always)" {
					pressTracker(t, f, surface.Selection{Author: fake.Person("replacement-owner"), Ref: ref, Token: c.Token})
				}
			}
			if calls.Load() != 2 || len(capture.events()) != 2 {
				t.Fatal("fresh replacement consent not honored")
			}
			var grantor string
			f.fe.Outbox.Store.DB.QueryRow(`SELECT grantor FROM report_sharing`).Scan(&grantor)
			if grantor != "chat:replacement-owner" {
				t.Fatal("grantor not replaced")
			}
		})
	}
}

func TestTrackerConsentUnchangedOwnerAcrossFrontEnds(t *testing.T) {
	for _, client := range []string{"chat", "other"} {
		t.Run(client, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			f.fe.People = people.New([]people.Person{{Name: "owner", IDs: []string{"chat:" + owner, "other:second-id"}}}, "owner", nil)
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
			// Same identity set, reordered configuration and another front end.
			d := people.New([]people.Person{{Name: "owner", IDs: []string{"other:second-id", "chat:" + owner}}}, "owner", nil)
			restartConsentFront(t, f, d, client)
			offer(t, f, reportFailure(t, f, "second", "login"))
			flushTracker(t, f)
			recipient := owner
			if client == "other" {
				recipient = "second-id"
			}
			_, m := recipientOffer(t, f, recipient)
			if calls.Load() != 2 || len(capture.events()) != 2 || !strings.Contains(m.Text, "Sent automatically") {
				t.Fatal("same owner's cross-front-end consent lost")
			}
		})
	}
}

func TestTrackerConsentLegacyAndChangedMappingFailClosed(t *testing.T) {
	for _, mode := range []string{"legacy", "added-identity", "invalid-grantor"} {
		t.Run(mode, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
			d := testPeople()
			if mode == "legacy" {
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_sharing SET owner_provenance='',grantor=''`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "invalid-grantor" {
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_sharing SET grantor='chat:someone-else'`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "added-identity" {
				d = people.New([]people.Person{{Name: "owner", IDs: []string{"chat:" + owner, "other:new-id"}}}, "owner", nil)
			}
			restartConsentFront(t, f, d, "chat")
			offer(t, f, reportFailure(t, f, "second", "login"))
			flushTracker(t, f)
			_, m := recipientOffer(t, f, owner)
			if len(m.Choices) != 3 || calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatal("unverifiable consent remained active")
			}
			if mode == "added-identity" {
				restartConsentFront(t, f, testPeople(), "chat")
				offer(t, f, reportFailure(t, f, "restored", "failed"))
				flushTracker(t, f)
				if calls.Load() != 1 || len(capture.events()) != 1 {
					t.Fatal("restored configuration revived retired consent")
				}
			}

		})
	}
}

func TestTrackerConsentRecheckedBeforeReservation(t *testing.T) {
	for _, label := range []string{"Summarize and send", "Summarize and send (always)"} {
		t.Run(label, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			summary := f.fe.ReportSummary
			f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
				d, err := summary(ctx, id, pos)
				f.fe.People = people.New([]people.Person{{Name: "owner", IDs: []string{"chat:" + owner, "other:changed-id"}}}, "owner", nil)
				return d, err
			}
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			pressTracker(t, f, trackerChoice(t, f, 0, label))
			if calls.Load() != 1 || len(capture.events()) != 0 {
				t.Fatal("mapping change during summary authorized send")
			}
			var reserved int
			f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_sends WHERE reserved_at IS NOT NULL`).Scan(&reserved)
			if reserved != 0 {
				t.Fatal("mapping change reserved network attempt")
			}
			// The owner pressed no Stop: the notice names the identity change.
			_, m := trackerMessageAt(t, f, 0)
			if strings.Contains(m.Text, "Automatic sending was stopped") || !strings.Contains(m.Text, "Your configured identities changed while the report was being summarized. Nothing was sent.") {
				t.Fatalf("mapping change shown with the wrong reason: %q", m.Text)
			}
			f.fe.Language = "ja"
			if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET report_revision=report_revision+1`); err != nil {
				t.Fatal(err)
			}
			flushTracker(t, f)
			_, m = trackerMessageAt(t, f, 0)
			if strings.Contains(m.Text, "自動送信") || !strings.Contains(m.Text, "レポートの要約中に、設定されたあなたの識別情報が変更されました。何も送信されていません。") {
				t.Fatalf("Japanese mapping change shown with the wrong reason: %q", m.Text)
			}
		})
	}
}

func TestTrackerConsentConfigurationRoundTrip(t *testing.T) {
	for _, mode := range []string{"owner", "destination", "empty-destination", "offers-off", "no-front-end"} {
		t.Run(mode, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			originalPeople, originalTracker, originalDraft := f.fe.People, f.fe.ReportTracker, f.fe.ReportDraft
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
			restartConsentFront(t, f, originalPeople, "chat")
			switch mode {
			case "owner":
				f.fe.People = people.New([]people.Person{{Name: "replacement", IDs: []string{"chat:replacement-owner"}}}, "replacement", nil)
			case "destination":
				var err error
				f.fe.ReportTracker, err = report.NewTracker("https://different-key@tracker.invalid/2")
				if err != nil {
					t.Fatal(err)
				}
			case "empty-destination":
				f.fe.ReportTracker = nil
			case "offers-off", "no-front-end":
				f.fe.ReportTracker, f.fe.ReportDraft = nil, nil
			}
			if mode == "no-front-end" {
				if err := ReconcileReportConsent(context.Background(), f.fe.Outbox.Store, f.fe.People, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				flushTracker(t, f)
			}
			if calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatal("changed configuration spent quota or sent without consent")
			}
			restartConsentFront(t, f, originalPeople, "chat")
			f.fe.ReportTracker, f.fe.ReportDraft = originalTracker, originalDraft
			offer(t, f, reportFailure(t, f, "restored", "login"))
			flushTracker(t, f)
			_, m := recipientOffer(t, f, owner)
			if len(m.Choices) != 3 || calls.Load() != 1 || len(capture.events()) != 1 {
				t.Fatalf("restored configuration revived consent: choices=%d summaries=%d sends=%d", len(m.Choices), calls.Load(), len(capture.events()))
			}
			pressTracker(t, f, trackerChoice(t, f, 1, "Summarize and send (always)"))
			if calls.Load() != 2 || len(capture.events()) != 2 {
				t.Fatal("fresh consent was not honored after restoring configuration")
			}
		})
	}
}
