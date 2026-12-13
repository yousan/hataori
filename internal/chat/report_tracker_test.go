package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type trackerCapture struct {
	mu     sync.Mutex
	bodies []string
	status int
}

func (c *trackerCapture) events() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.bodies...)
}
func trackerFront(t *testing.T) (*front, *trackerCapture, *atomic.Int32) {
	t.Helper()
	f := reportFront(t)
	capture := &trackerCapture{status: 200}
	calls := new(atomic.Int32)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capture.mu.Lock()
		capture.bodies = append(capture.bodies, string(b))
		status := capture.status
		capture.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL + "/1")
	u.User = url.User("fixture-key")
	tracker, err := report.NewTracker(u.String())
	if err != nil {
		t.Fatal(err)
	}
	tracker.Transport = server.Client().Transport
	f.fe.ReportTracker = tracker
	f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
		calls.Add(1)
		d, _, err := f.fe.ReportDraft(ctx, id, pos)
		return report.WithSummary(d, "crashed", nil), err
	}
	return f, capture, calls
}
func trackerMessageAt(t *testing.T, f *front, index int) (surface.MessageRef, surface.Message) {
	t.Helper()
	posts, _ := f.dmPosts()
	if len(posts) <= index {
		t.Fatalf("only %d offers", len(posts))
	}
	ref := posts[index].Ref
	m := posts[index].Message
	for _, call := range f.driver.Calls(f.dm()) {
		if call.Op == fake.OpEdit && call.Ref == ref {
			m = call.Message
		}
	}
	return ref, m
}
func trackerChoice(t *testing.T, f *front, index int, label string) surface.Selection {
	t.Helper()
	ref, m := trackerMessageAt(t, f, index)
	for _, c := range m.Choices {
		if c.Label == label {
			return surface.Selection{Author: fake.Person(owner), Ref: ref, Token: c.Token}
		}
	}
	t.Fatalf("choice %s missing: %+v", label, m)
	return surface.Selection{}
}
func flushTracker(t *testing.T, f *front) {
	t.Helper()
	for range 2 {
		if err := f.fe.flushReportOffers(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
func pressTracker(t *testing.T, f *front, s surface.Selection) {
	t.Helper()
	f.fe.Choice(s)
	f.fe.bg.Wait()
	flushTracker(t, f)
}

func TestTrackerOfferDefaultHasNoSendChoice(t *testing.T) {
	f := reportFront(t)
	f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
		t.Fatal("unexpected summary")
		return report.Draft{}, nil
	}
	offer(t, f, reportFailure(t, f, "default", "crashed"))
	_, m := f.dmPosts()
	if len(m.Choices) != 1 || m.Choices[0].Label != "Request agent summary" || !strings.Contains(m.Text, "Nothing is submitted automatically.") || !strings.Contains(m.Text, "Review issue draft") {
		t.Fatalf("default changed: %+v", m)
	}
}

// Exercise every persisted delivery state, including interrupted attempts, with
// a real draft URL present in storage. Only the private no-destination offer
// may expose that URL; removing it must not remove the draft or event receipt.
func TestTrackerMessagesOmitIssueLink(t *testing.T) {
	f, capture, summaries := trackerFront(t)
	offer(t, f, reportFailure(t, f, "link-free", "crashed"))
	var o reportOffer
	var raw string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT id,count,message FROM report_offers`).Scan(&o.id, &o.count, &raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &o.notice); err != nil {
		t.Fatal(err)
	}
	if o.notice.Draft.URL == "" {
		t.Fatal("missing draft URL fixture")
	}
	const receipt = `{"extra":{"summary":"The start operation failed."}}`
	for _, state := range []string{"", "summarizing", "sending", "sent", "automatic", "no", "limited", "summary_failed", "unconfirmed", "stopped"} {
		t.Run(state, func(t *testing.T) {
			if state != "" {
				stored := state
				if state == "automatic" {
					stored = "sent"
				}
				if _, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO report_sends(offer,destination,state,automatic,payload) VALUES(?,?,?,?,?) ON CONFLICT(offer) DO UPDATE SET state=excluded.state,automatic=excluded.automatic,payload=excluded.payload`, o.id, f.fe.ReportTracker.Identity(), stored, state == "automatic", receipt); err != nil {
					t.Fatal(err)
				}
			}
			m, err := f.fe.trackerMessage(context.Background(), o)
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Links) != 0 {
				t.Fatalf("unexpected issue links: %+v", m.Links)
			}
			for _, text := range []string{m.Text, m.AttachmentNotice} {
				for _, forbidden := range []string{o.notice.Draft.URL, "File issue yourself", "File on GitHub yourself", "Review issue draft"} {
					if strings.Contains(text, forbidden) {
						t.Fatalf("%s exposes issue link: %s", state, text)
					}
				}
				if !strings.Contains(text, "Destination:") || !strings.Contains(text, "agent quota") {
					t.Fatalf("missing notice: %s", text)
				}
			}
			if state == "" {
				if len(m.Choices) != 3 || !strings.Contains(m.Text, o.notice.Draft.Markdown) {
					t.Fatalf("lost draft or choices: %+v", m)
				}
			} else if !strings.Contains(m.Text, receipt) {
				t.Fatalf("lost exact event: %+v", m)
			}
			if state == "automatic" && !strings.Contains(m.Text, "Sent automatically") {
				t.Fatal("lost automatic status")
			}
		})
	}
	if summaries.Load() != 0 || len(capture.events()) != 0 {
		t.Fatal("rendering sent a report")
	}
}

func TestTrackerLinkRemovalRefreshesExistingOffer(t *testing.T) {
	f, capture, summaries := trackerFront(t)
	offer(t, f, reportFailure(t, f, "old-link", "crashed"))
	ref, m := trackerMessageAt(t, f, 0)
	m.Links = []surface.Link{{Label: "File on GitHub yourself", URL: "https://example.invalid/new"}}
	if err := f.driver.Edit(context.Background(), ref, m); err != nil {
		t.Fatal(err)
	}
	// The previous presentation key included the now-removed link label.
	oldConfiguration, err := json.Marshal([]any{f.fe.ReportTracker.Identity(), f.fe.ReportPrivacyNote, true, "File on GitHub yourself"})
	if err != nil {
		t.Fatal(err)
	}
	oldKey := fmt.Sprintf("%x", sha256.Sum256(oldConfiguration))
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET report_presentation=?`, oldKey); err != nil {
		t.Fatal(err)
	}
	flushTracker(t, f)
	_, m = trackerMessageAt(t, f, 0)
	if len(m.Links) != 0 || strings.Contains(m.Text, "File on GitHub yourself") || strings.Contains(m.Text, "https://example.invalid/new") {
		t.Fatalf("old link survived upgrade: %+v", m)
	}
	if len(m.Choices) != 3 {
		t.Fatal("upgrade lost choices")
	}
	if summaries.Load() != 0 || len(capture.events()) != 0 {
		t.Fatal("presentation upgrade sent a report")
	}
}

func TestTrackerPrivacyOnceAndRestart(t *testing.T) {
	f, capture, calls := trackerFront(t)
	markers := []string{"conversation-marker", "title-marker", "repository-marker", "chat-id-marker", "user-marker", "/fixture/path-marker", "https://fixture.invalid/repo", "123456789012345678", "fixture_secret_abcdefghijklmnopqrstuvwxyz"}
	e := reportFailure(t, f, markers[3], "crashed "+markers[5])
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET title=?,repo=?,workspace=?,started_by=? WHERE id=?`, markers[1], markers[2], markers[5], markers[4], e.Thread); err != nil {
		t.Fatal(err)
	}
	f.event(t, e.Thread, "input", map[string]any{"text": markers[0], "turn": 1, "principal": "owner", "via": "web"})
	// Use a later failure so the real summary selector sees the planted input.
	if err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error { var err error; e.Pos, err = tx.Append(context.Background(), e); return err }); err != nil {
		t.Fatal(err)
	}
	f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
		calls.Add(1)
		return report.Summarize(ctx, f.fe.Outbox.Store.DB, id, pos, func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "fake"} }, nil, func(_ context.Context, _, _, prompt string) (string, error) {
			if !strings.Contains(prompt, markers[0]) {
				t.Error("summary did not exercise conversation boundary")
			}
			return "crashed " + strings.Join(markers, " "), nil
		})
	}
	f.fe.ReportPrivacyNote = "Fixture retention notice."
	offer(t, f, e)
	_, before := f.dmPosts()
	if len(before.Choices) != 3 || !strings.Contains(before.Text, f.fe.ReportTracker.Host()) || !strings.Contains(before.Text, "agent quota") || !strings.Contains(before.Text, f.fe.ReportPrivacyNote) {
		t.Fatalf("missing informed choice: %+v", before)
	}
	choice := trackerChoice(t, f, 0, "Summarize and send")
	for _, mutate := range []func(*surface.Selection){func(s *surface.Selection) { s.Author = fake.Person("wrong-owner") }, func(s *surface.Selection) { s.Ref.ID = "wrong-message" }, func(s *surface.Selection) { s.Ref.Conv.Channel = "wrong-channel" }} {
		bad := choice
		mutate(&bad)
		pressTracker(t, f, bad)
	}
	if calls.Load() != 0 || len(capture.events()) != 0 {
		t.Fatal("unauthorized disclosure")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { f.fe.pressReportSend(choice, strings.TrimPrefix(choice.Token, reportSendToken)) })
	}
	wg.Wait()
	flushTracker(t, f)
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("duplicate summary or send")
	}
	body := capture.events()[0]
	for _, marker := range markers {
		if strings.Contains(body, marker) {
			t.Fatalf("leaked marker %q: %s", marker, body)
		}
	}
	for _, private := range []string{f.driver.Link(f.conv(e.Thread)), f.fe.ReportPrivacyNote, "fixture-key"} {
		if strings.Contains(body, private) {
			t.Fatalf("leaked context %q", private)
		}
	}
	var got report.TrackerEvent
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	var fingerprint string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT fingerprint FROM report_offers`).Scan(&fingerprint); err != nil {
		t.Fatal(err)
	}
	if len(got.Fingerprint) != 1 || got.Fingerprint[0] != fingerprint || got.Message == "" || got.Extra.Summary == "" {
		t.Fatalf("missing draft fields: %s", body)
	}
	_, after := f.dmPosts()
	if !strings.Contains(after.Text, "Sent to "+f.fe.ReportTracker.Host()) || !strings.Contains(after.Text, body) {
		t.Fatal("receipt does not show exact sent event")
	}
	fresh := &FrontEnd{Name: f.fe.Name, Driver: f.driver, Outbox: f.fe.Outbox, People: f.fe.People, ReportDraft: f.fe.ReportDraft, ReportSummary: f.fe.ReportSummary, ReportTracker: f.fe.ReportTracker, Log: f.fe.Log}
	fresh.Choice(choice)
	fresh.bg.Wait()
	if err := fresh.flushReportOffers(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("restart replay sent again")
	}
}

func TestTrackerAlwaysStopAndNewConsent(t *testing.T) {
	f, capture, calls := trackerFront(t)
	offer(t, f, reportFailure(t, f, "first", "crashed"))
	first := trackerChoice(t, f, 0, "Summarize and send (always)")
	pressTracker(t, f, first)
	oldStop := trackerChoice(t, f, 0, "Stop sending automatically")
	previous := f.fe
	f.fe = &FrontEnd{Name: previous.Name, Driver: previous.Driver, Outbox: previous.Outbox, People: previous.People, Scopes: previous.Scopes, ReportDraft: previous.ReportDraft, ReportSummary: previous.ReportSummary, ReportTracker: previous.ReportTracker, Log: previous.Log}

	offer(t, f, reportFailure(t, f, "repeat", "crashed"))
	flushTracker(t, f)
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("same group summarized twice")
	}
	offer(t, f, reportFailure(t, f, "second", "login"))
	flushTracker(t, f)
	posts, _ := f.dmPosts()
	if len(posts[1].Message.Choices) != 1 || posts[1].Message.Choices[0].Label != "Stop sending automatically" {
		t.Fatal("automatic offer asked for consent again")
	}
	_, m := trackerMessageAt(t, f, 1)
	if !strings.Contains(m.Text, "Sent automatically") || !strings.Contains(m.AttachmentNotice, "Sent automatically") {
		t.Fatalf("missing automatic receipt: %+v", m)
	}
	if calls.Load() != 2 || len(capture.events()) != 2 {
		t.Fatal("automatic choice not applied")
	}
	stop := trackerChoice(t, f, 1, "Stop sending automatically")
	pressTracker(t, f, stop)
	f.fe.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	offer(t, f, reportFailure(t, f, "third", "crashed"))
	_, m = trackerMessageAt(t, f, 2)
	if len(m.Choices) != 3 || calls.Load() != 2 || len(capture.events()) != 2 {
		t.Fatal("stop did not clear consent")
	}
	pressTracker(t, f, trackerChoice(t, f, 2, "Summarize and send (always)"))
	// A previous generation cannot revoke this fresh opt-in. A newly rendered
	// Stop on that very same old message must work for the new generation.
	pressTracker(t, f, oldStop)
	var n int
	f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_sharing`).Scan(&n)
	if n != 1 {
		t.Fatal("old Stop revoked new consent")
	}
	pressTracker(t, f, trackerChoice(t, f, 1, "Stop sending automatically"))
	f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_sharing`).Scan(&n)
	if n != 0 {
		t.Fatal("new Stop on old offer did not work")
	}
}

func TestTrackerDeclineDestinationBindingAndNoBacklog(t *testing.T) {
	f, capture, calls := trackerFront(t)
	offer(t, f, reportFailure(t, f, "first", "crashed"))
	once := trackerChoice(t, f, 0, "Summarize and send")
	always := trackerChoice(t, f, 0, "Summarize and send (always)")
	no := trackerChoice(t, f, 0, "Don't send")
	original := f.fe.ReportTracker
	other, _ := report.NewTracker("https://fixture-key@not-contacted.invalid/2")
	f.fe.ReportTracker = other
	pressTracker(t, f, once)
	pressTracker(t, f, always)
	if calls.Load() != 0 {
		t.Fatal("old destination button accepted")
	}
	f.fe.ReportTracker = original
	pressTracker(t, f, no)
	pressTracker(t, f, once)
	pressTracker(t, f, always)
	if calls.Load() != 0 || len(capture.events()) != 0 {
		t.Fatal("declined offer sent")
	}
	_, m := f.dmPosts()
	if !strings.Contains(m.Text, "Nothing was sent.") {
		t.Fatal("decline missing")
	}
	offer(t, f, reportFailure(t, f, "second", "login"))
	offer(t, f, reportFailure(t, f, "backlog", "failed"))
	pressTracker(t, f, trackerChoice(t, f, 1, "Summarize and send (always)"))
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("pre-consent backlog sent automatically")
	}
}

func TestTrackerLimitAndUnconfirmedNeverRetry(t *testing.T) {
	f, capture, calls := trackerFront(t)
	now := time.Now()
	f.fe.Now = func() time.Time { return now }
	load := f.fe.ReportDraft
	f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
		d, p, err := load(ctx, id, pos)
		d.Adapter = fmt.Sprintf("fake-%d", id)
		return d, p, err
	}
	for i := range 21 {
		offer(t, f, reportFailure(t, f, fmt.Sprintf("failure-%d", i), "crashed"))
		s := trackerChoice(t, f, i, "Summarize and send")
		pressTracker(t, f, s)
		pressTracker(t, f, s)
	}
	if len(capture.events()) != 20 {
		t.Fatalf("sent %d", len(capture.events()))
	}
	_, m := trackerMessageAt(t, f, 20)
	if !strings.Contains(m.Text, "Hourly report limit reached") {
		t.Fatal("limit not shown")
	}
	now = now.Add(time.Hour + time.Millisecond)
	capture.mu.Lock()
	capture.status = 500
	capture.mu.Unlock()
	offer(t, f, reportFailure(t, f, "unconfirmed", "crashed"))
	s := trackerChoice(t, f, 21, "Summarize and send")
	pressTracker(t, f, s)
	pressTracker(t, f, s)
	if len(capture.events()) != 21 {
		t.Fatal("failed send retried")
	}
	_, m = trackerMessageAt(t, f, 21)
	if !strings.Contains(m.Text, "unconfirmed") {
		t.Fatal("failure not shown")
	}
	if calls.Load() != 22 {
		t.Fatal("summary replayed")
	}
}

func TestTrackerInterruptedClaimsAndStopDuringSummary(t *testing.T) {
	f, capture, calls := trackerFront(t)
	offer(t, f, reportFailure(t, f, "first", "crashed"))
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
	stop := trackerChoice(t, f, 0, "Stop sending automatically")
	summary := f.fe.ReportSummary
	f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
		f.fe.pressReportSend(stop, strings.TrimPrefix(stop.Token, reportSendToken))
		return summary(ctx, id, pos)
	}
	offer(t, f, reportFailure(t, f, "second", "login"))
	flushTracker(t, f)
	if len(capture.events()) != 1 || calls.Load() != 2 {
		t.Fatal("stop during summary did not prevent sending")
	}
	_, m := trackerMessageAt(t, f, 1)
	if !strings.Contains(m.Text, "Automatic sending was stopped") {
		t.Fatal("stopped summary not shown")
	}
	for i, state := range []string{"summarizing", "sending"} {
		f.fe.Now = func() time.Time { return time.Now().Add(time.Duration(25*(i+1)) * time.Hour) }
		offer(t, f, reportFailure(t, f, state, "crashed"))
		s := trackerChoice(t, f, i+2, "Summarize and send")
		if _, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO report_sends(offer,destination,state) SELECT id,?,? FROM report_offers ORDER BY id DESC LIMIT 1`, f.fe.ReportTracker.Identity(), state); err != nil {
			t.Fatal(err)
		}
		pressTracker(t, f, s)
	}
	if len(capture.events()) != 1 || calls.Load() != 2 {
		t.Fatal("interrupted operation replayed")
	}
}

func TestTrackerSummaryFailureSendsNothing(t *testing.T) {
	f, capture, _ := trackerFront(t)
	f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
		return report.Draft{}, errors.New("private-error-marker")
	}
	offer(t, f, reportFailure(t, f, "failed-summary", "crashed"))
	s := trackerChoice(t, f, 0, "Summarize and send")
	pressTracker(t, f, s)
	pressTracker(t, f, s)
	_, m := f.dmPosts()
	if len(capture.events()) != 0 || strings.Contains(m.Text, "private-error-marker") || !strings.Contains(m.Text, "summary could not be completed") {
		t.Fatalf("unsafe failure: %+v", m)
	}
}

func TestTrackerGroupSummarizesFirstFailure(t *testing.T) {
	f, capture, calls := trackerFront(t)
	first := reportFailure(t, f, "first", "crashed")
	offer(t, f, first)
	offer(t, f, reportFailure(t, f, "later", "crashed"))
	summary := f.fe.ReportSummary
	f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
		if id != int64(first.Thread) || pos != first.Pos {
			t.Errorf("summarized later group failure")
		}
		return summary(ctx, id, pos)
	}
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send"))
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("group not sent exactly once")
	}
}

// This is a composed automatic-send gate, not just a syntax scrubber test.
// The readable summary used for a manually reviewed draft must not disclose
// prose identifiers when the next group is sent without another owner choice.
func TestTrackerAutomaticSummaryPrivacy(t *testing.T) {
	f, capture, calls := trackerFront(t)
	offer(t, f, reportFailure(t, f, "first", "crashed"))
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
	second := reportFailure(t, f, "chat-marker", "login")
	markers := []string{"repository-marker", "title-marker", "user-marker", "conversation-marker"}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET repo=?,title=?,started_by=? WHERE id=?`, markers[0], markers[1], markers[2], second.Thread); err != nil {
		t.Fatal(err)
	}
	f.event(t, second.Thread, "input", map[string]any{"text": markers[3], "turn": 1, "principal": "owner", "via": "web"})
	if err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
		var err error
		second.Pos, err = tx.Append(context.Background(), second)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
		calls.Add(1)
		return report.Summarize(ctx, f.fe.Outbox.Store.DB, id, pos, func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "fake"} }, nil, func(_ context.Context, _, _, prompt string) (string, error) {
			if !strings.Contains(prompt, markers[3]) {
				t.Error("automatic summary did not read planted conversation")
			}
			return "Failure while working on " + strings.Join(markers, " "), nil
		})
	}
	offer(t, f, second)
	flushTracker(t, f)
	events := capture.events()
	if calls.Load() != 2 || len(events) != 2 {
		t.Fatal("automatic summary/event was omitted")
	}
	var event report.TrackerEvent
	if err := json.Unmarshal([]byte(events[1]), &event); err != nil {
		t.Fatal(err)
	}
	if event.Extra.Summary == "" {
		t.Fatal("required summary was dropped")
	}
	for _, marker := range markers {
		if strings.Contains(events[1], marker) {
			t.Errorf("automatic event leaked planted prose marker %q", marker)
		}
	}
}

func TestTrackerSummaryCannotReplaceDraftFacts(t *testing.T) {
	f, capture, _ := trackerFront(t)
	first := reportFailure(t, f, "first", "crashed")
	f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
		return report.Draft{Title: "private-title", Reason: "private-reason", Version: "private-version", Adapter: "private-adapter", Summary: "velvet otter"}, nil
	}
	offer(t, f, first)
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send"))
	events := capture.events()
	if len(events) != 1 {
		t.Fatal("event suppressed")
	}
	for _, secret := range []string{"private-title", "private-reason", "private-version", "private-adapter", "velvet otter"} {
		if strings.Contains(events[0], secret) {
			t.Errorf("summary replaced trusted facts: %s", secret)
		}
	}
	var event report.TrackerEvent
	if err := json.Unmarshal([]byte(events[0]), &event); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(event.Message, "crashed") || !strings.Contains(event.Extra.Summary, "crashed") || !strings.Contains(event.Extra.Summary, "agent prose not accepted") {
		t.Fatal("useful facts or fallback disclosure missing")
	}
}

// A saved snapshot keeps the facts an earlier build recorded, such as a reason
// that build scrubbed to <redacted>. The summary turn chooses a presentation of
// the fresh draft; that choice is kept and rendered from the saved facts.
func TestTrackerSummaryChoiceSurvivesSavedFactsDifference(t *testing.T) {
	for _, tc := range []struct{ choice, prefix string }{
		{"operation-first", "Operation: "},
		{"cause-first", "Reported cause: "},
		{"velvet otter", "Fact summary (agent prose not accepted): Operation: "},
	} {
		t.Run(tc.choice, func(t *testing.T) {
			f, capture, _ := trackerFront(t)
			first := reportFailure(t, f, "first", "crashed")
			f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
				return report.SummarizeTracker(ctx, f.fe.Outbox.Store.DB, id, pos, func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "fake"} }, func(string, string) string { return "" }, func(context.Context, string, string, string) (string, error) {
					return tc.choice, nil
				})
			}
			offer(t, f, first)
			var raw string
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT draft FROM report_failures WHERE pos=?`, first.Pos).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var saved report.Draft
			if err := json.Unmarshal([]byte(raw), &saved); err != nil {
				t.Fatal(err)
			}
			saved.Reason = "<redacted>"
			b, _ := json.Marshal(saved)
			if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_failures SET draft=? WHERE pos=?`, string(b), first.Pos); err != nil {
				t.Fatal(err)
			}
			pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send"))
			events := capture.events()
			if len(events) != 1 {
				t.Fatalf("sent %d events", len(events))
			}
			var event report.TrackerEvent
			if err := json.Unmarshal([]byte(events[0]), &event); err != nil {
				t.Fatal(err)
			}
			summary := event.Extra.Summary
			if !strings.HasPrefix(summary, tc.prefix) {
				t.Fatalf("summary %q does not start with %q", summary, tc.prefix)
			}
			if !strings.Contains(summary, "Reported cause: <redacted>.") || strings.Contains(summary, "crashed") {
				t.Fatalf("summary not rendered from the saved facts: %q", summary)
			}
		})
	}
}
