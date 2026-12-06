package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/forge/github"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func reportFront(t *testing.T) *front {
	f := newFront(t, workspaces{})
	f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
		return report.LoadFailure(ctx, f.fe.Outbox.Store.DB, id, pos, func(string) agent.ReportIdentity { return agent.ReportIdentity{Name: "fake"} }, func(title, body string) string { return github.NewIssueURL("yousan", "hataori", title, body) })
	}
	return f
}

func reportFailure(t *testing.T, f *front, key, reason string) control.Event {
	t.Helper()
	ctx := context.Background()
	id := f.bareThread(t, key)
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET state='failed' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	res, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO sessions(thread_id,agent,state,created_at,updated_at) VALUES(?,'fake','failed',0,0)`, id)
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := res.LastInsertId()
	b, _ := json.Marshal(map[string]any{"session": sid, "from": "creating", "to": "failed", "reason": reason, "detail": "private-conversation-marker"})
	e := control.Event{Thread: id, Kind: "state", Time: time.Now(), Data: b}
	if err := f.fe.Outbox.Store.Update(ctx, func(tx *store.Tx) error { var err error; e.Pos, err = tx.Append(ctx, e); return err }); err != nil {
		t.Fatal(err)
	}
	return e
}

func offer(t *testing.T, f *front, e control.Event) {
	t.Helper()
	ctx := context.Background()
	if err := f.fe.reportEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.flushReportOffers(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReportOffersDeduplicateAndRestart(t *testing.T) {
	f := reportFront(t)
	ctx := context.Background()
	first := reportFailure(t, f, "first", "crashed")
	offer(t, f, first)
	posts, m := f.dmPosts()
	d, _, err := f.fe.ReportDraft(ctx, int64(first.Thread), first.Pos)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("#%d", first.Thread), f.driver.Link(f.conv(first.Thread)), d.Markdown, d.URL} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("missing %q in %s", want, m.Text)
		}
	}
	if len(posts) != 1 || strings.Contains(m.Text, "private-conversation-marker") {
		t.Fatalf("posts=%d message=%s", len(posts), m.Text)
	}
	second := reportFailure(t, f, "second", "crashed")
	offer(t, f, second)
	posts, m = f.dmPosts()
	if len(posts) != 1 || !strings.Contains(m.Text, "2 failures") || !strings.Contains(m.Text, fmt.Sprintf("#%d", second.Thread)) {
		t.Fatalf("posts=%d message=%s", len(posts), m.Text)
	}
	// A fresh front end has no in-memory delivery knowledge. Replaying both
	// events and flushing still sends and edits nothing.
	fresh := &FrontEnd{Name: f.fe.Name, Driver: f.driver, Outbox: f.fe.Outbox, People: f.fe.People, Scopes: f.fe.Scopes, ReportDraft: f.fe.ReportDraft, Log: f.fe.Log}
	before := len(f.driver.Calls(f.dm()))
	for _, e := range []control.Event{first, second} {
		if err := fresh.reportEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := fresh.flushReportOffers(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(f.driver.Calls(f.dm())); got != before {
		t.Fatalf("restart made %d calls", got-before)
	}
	f.fe.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	third := reportFailure(t, f, "third", "crashed")
	offer(t, f, third)
	posts, _ = f.dmPosts()
	if len(posts) != 2 {
		t.Fatalf("after 24h: %d posts", len(posts))
	}
}

func TestReportOffersOffAndRestoredLink(t *testing.T) {
	for _, mode := range []string{"off", "restored"} {
		t.Run(mode, func(t *testing.T) {
			f := reportFront(t)
			e := reportFailure(t, f, "failure", "crashed")
			if mode == "off" {
				f.fe.ReportDraft = nil
			} else {
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE links SET output_after=? WHERE thread_id=?`, e.Pos, e.Thread); err != nil {
					t.Fatal(err)
				}
			}
			offer(t, f, e)
			posts, _ := f.dmPosts()
			if len(posts) != 0 {
				t.Fatal("unexpected offer")
			}
		})
	}
}

func TestReportOffersDoNotRetryAmbiguousPost(t *testing.T) {
	f := reportFront(t)
	e := reportFailure(t, f, "failure", "crashed")
	if err := f.fe.reportEvent(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	// A crash after recording POST intent (including after a successful
	// remote POST but before saving its receipt) cannot create another DM.
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET attempted=1`); err != nil {
		t.Fatal(err)
	}
	offer(t, f, e)
	posts, _ := f.dmPosts()
	if len(posts) != 0 {
		t.Fatal("reposted uncertain delivery")
	}
}

func TestReportOffersEventReader(t *testing.T) {
	f := reportFront(t)
	e := reportFailure(t, f, "reader", "crashed")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.fe.show(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "recorded report", func() bool {
		var n int
		f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_failures WHERE pos=?`, e.Pos).Scan(&n)
		return n == 1
	})
	if err := f.fe.flushReportOffers(ctx); err != nil {
		t.Fatal(err)
	}
	posts, _ := f.dmPosts()
	if len(posts) != 1 {
		t.Fatalf("%d posts", len(posts))
	}
}

func TestReportOfferDestinationRemainsOwnerBound(t *testing.T) {
	f := reportFront(t)
	e := reportFailure(t, f, "failure", "crashed")
	if err := f.fe.reportEvent(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET recipient='former-owner'`); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.flushReportOffers(context.Background()); err != nil {
		t.Fatal(err)
	}
	posts, _ := f.dmPosts()
	if len(posts) != 0 {
		t.Fatal("sent to former owner")
	}
	for _, c := range f.driver.Calls(surface.Conversation{Channel: "former-owner"}) {
		if c.Op == fake.OpPost {
			t.Fatal("sent to former owner")
		}
	}
}

func TestReportOffersRecoverQueuedFailureAndDestination(t *testing.T) {
	f := reportFront(t)
	first := reportFailure(t, f, "first", "crashed")
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET state='idle' WHERE id=?`, first.Thread); err != nil {
		t.Fatal(err)
	}
	offer(t, f, first)
	posts, _ := f.dmPosts()
	if len(posts) != 1 {
		t.Fatal("lost failure after recovery")
	}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE report_offers SET recipient='former-owner'`); err != nil {
		t.Fatal(err)
	}
	second := reportFailure(t, f, "second", "crashed")
	offer(t, f, second)
	posts, _ = f.dmPosts()
	if len(posts) != 2 {
		t.Fatal("new failure swallowed by former destination")
	}
}

func TestReportOfferFailedEditDoesNotBlockLaterGroups(t *testing.T) {
	f := reportFront(t)
	first := reportFailure(t, f, "first", "crashed")
	offer(t, f, first)
	second := reportFailure(t, f, "second", "crashed")
	third := reportFailure(t, f, "third", "login")
	for _, e := range []control.Event{second, third} {
		if err := f.fe.reportEvent(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	f.driver.Fail(fake.OpEdit, 1, nil)
	if err := f.fe.flushReportOffers(context.Background()); err == nil {
		t.Fatal("expected edit failure")
	}
	posts, _ := f.dmPosts()
	if len(posts) != 2 {
		t.Fatal("failed edit blocked later group")
	}
}

func TestReportOfferDefiniteRefusalIsNotRetried(t *testing.T) {
	f := reportFront(t)
	e := reportFailure(t, f, "first", "crashed")
	if err := f.fe.reportEvent(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	f.driver.Fail(fake.OpPost, 1, surface.ErrRefused)
	if err := f.fe.flushReportOffers(context.Background()); err == nil {
		t.Fatal("expected refusal")
	}
	if err := f.fe.flushReportOffers(context.Background()); err != nil {
		t.Fatal(err)
	}
	posts, _ := f.dmPosts()
	if len(posts) != 0 {
		t.Fatalf("refused offer was retried: posts=%d", len(posts))
	}
}

func TestReportOffersSeparateVersionAndAdapter(t *testing.T) {
	f := reportFront(t)
	load := f.fe.ReportDraft
	for i, field := range []string{"original", "version", "adapter"} {
		f.fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
			d, p, err := load(ctx, id, pos)
			if field == "version" {
				d.Version += " other"
			}
			if field == "adapter" {
				d.Adapter = "other"
			}
			return d, p, err
		}
		offer(t, f, reportFailure(t, f, fmt.Sprintf("thread-%d", i), "crashed"))
	}
	posts, _ := f.dmPosts()
	if len(posts) != 3 {
		t.Fatalf("distinct groups produced %d posts", len(posts))
	}
}

func TestReportOfferLatestDoesNotRegressAcrossReaders(t *testing.T) {
	f := reportFront(t)
	older := reportFailure(t, f, "older", "crashed")
	newer := reportFailure(t, f, "newer", "crashed")
	offer(t, f, newer)
	offer(t, f, older)
	posts, m := f.dmPosts()
	if len(posts) != 1 || !strings.Contains(m.Text, "2 failures") || !strings.Contains(m.Text, fmt.Sprintf("Latest thread: #%d ", newer.Thread)) {
		t.Fatalf("latest regressed: %s", m.Text)
	}
}

func TestReportOfferRetryBackoffAndPermanentEdit(t *testing.T) {
	for _, permanent := range []bool{false, true} {
		t.Run(fmt.Sprint(permanent), func(t *testing.T) {
			f := reportFront(t)
			now := time.Now()
			f.fe.Now = func() time.Time { return now }
			offer(t, f, reportFailure(t, f, "first", "crashed"))
			second := reportFailure(t, f, "second", "crashed")
			if err := f.fe.reportEvent(context.Background(), second); err != nil {
				t.Fatal(err)
			}
			var cause error
			if permanent {
				cause = surface.ErrRefused
			}
			f.driver.Fail(fake.OpEdit, 1, cause)
			if err := f.fe.flushReportOffers(context.Background()); err == nil {
				t.Fatal("expected failure")
			}
			before := len(f.driver.Calls(f.dm()))
			if err := f.fe.flushReportOffers(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(f.driver.Calls(f.dm())) != before {
				t.Fatal("retried without backoff")
			}
			now = now.Add(2 * time.Hour)
			if err := f.fe.flushReportOffers(context.Background()); err != nil {
				t.Fatal(err)
			}
			after := len(f.driver.Calls(f.dm()))
			if permanent && after != before {
				t.Fatal("retried permanent refusal")
			}
			if !permanent && after != before+1 {
				t.Fatal("did not retry temporary edit")
			}
		})
	}
}
