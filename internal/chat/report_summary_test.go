package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestReportSummaryOwnerChoiceAndReplay(t *testing.T) {
	f := reportFront(t)
	var calls atomic.Int32
	e := reportFailure(t, f, "summary", "crashed")
	f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
		calls.Add(1)
		if id != int64(e.Thread) || pos != e.Pos {
			t.Errorf("wrong failure %d %d", id, pos)
		}
		d, _, err := f.fe.ReportDraft(ctx, id, pos)
		return report.WithSummary(d, "crashed", nil), err
	}
	offer(t, f, e)
	posts, m := f.dmPosts()
	if calls.Load() != 0 || len(m.Choices) != 1 || !strings.Contains(m.Text, "agent quota") {
		t.Fatalf("automatic call or missing choice: %+v", m)
	}
	s := surface.Selection{Author: fake.Person(owner), Ref: posts[0].Ref, Token: m.Choices[0].Token}
	bad := s
	bad.Author = fake.Person("not-owner")
	f.fe.Choice(bad)
	f.fe.bg.Wait()
	bad = s
	bad.Ref.ID = "unrelated-message"
	f.fe.Choice(bad)
	f.fe.bg.Wait()
	bad = s
	bad.Ref.Conv.Channel = "public-channel"
	f.fe.Choice(bad)
	f.fe.bg.Wait()
	if calls.Load() != 0 {
		t.Fatal("unauthorized choice spent quota")
	}
	f.fe.Choice(s)
	f.fe.Choice(s)
	f.fe.bg.Wait()
	posts, _ = f.dmPosts()
	if calls.Load() != 1 || len(posts) != 2 || !strings.Contains(posts[1].Message.Text, "Optional agent summary") {
		t.Fatalf("calls=%d posts=%d", calls.Load(), len(posts))
	}
	fresh := &FrontEnd{Name: f.fe.Name, Driver: f.driver, Outbox: f.fe.Outbox, People: f.fe.People, ReportDraft: f.fe.ReportDraft, ReportSummary: f.fe.ReportSummary, Log: f.fe.Log}
	fresh.Choice(s)
	fresh.bg.Wait()
	if calls.Load() != 1 {
		t.Fatal("restart replay spent quota")
	}
}

func TestReportSummaryStaleOffAndFailedRequest(t *testing.T) {
	f := reportFront(t)
	calls := 0
	f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
		calls++
		return report.Draft{}, errors.New("private-error-marker")
	}
	e := reportFailure(t, f, "first", "crashed")
	offer(t, f, e)
	posts, m := f.dmPosts()
	s := surface.Selection{Author: fake.Person(owner), Ref: posts[0].Ref, Token: m.Choices[0].Token}
	e2 := reportFailure(t, f, "second", "crashed")
	offer(t, f, e2)
	f.fe.Choice(s)
	f.fe.bg.Wait()
	if calls != 0 {
		t.Fatal("stale choice spent quota")
	}
	_, m = f.dmPosts()
	s.Token = m.Choices[0].Token
	saved := f.fe.ReportDraft
	f.fe.ReportDraft = nil
	f.fe.Choice(s)
	f.fe.bg.Wait()
	if calls != 0 {
		t.Fatal("disabled offer spent quota")
	}
	f.fe.ReportDraft = saved
	f.fe.Choice(s)
	f.fe.bg.Wait()
	f.fe.Choice(s)
	f.fe.bg.Wait()
	posts, _ = f.dmPosts()
	if calls != 1 || len(posts) != 2 || strings.Contains(posts[1].Message.Text, "private-error-marker") {
		t.Fatalf("calls=%d posts=%+v", calls, posts)
	}
}

func TestReportSummaryConcurrentChoiceHasOneClaim(t *testing.T) {
	f := reportFront(t)
	var calls atomic.Int32
	f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
		calls.Add(1)
		return report.Draft{}, errors.New("refused")
	}
	e := reportFailure(t, f, "first", "crashed")
	offer(t, f, e)
	posts, m := f.dmPosts()
	s := surface.Selection{Author: fake.Person(owner), Ref: posts[0].Ref, Token: m.Choices[0].Token}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { f.fe.pressReportSummary(s, strings.TrimPrefix(s.Token, reportSummaryToken)) })
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestReportSummaryRejectsUndeliveredVersion(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprint(refused), func(t *testing.T) {
			f := reportFront(t)
			calls := 0
			f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
				calls++
				return report.Draft{}, errors.New("refused")
			}
			first := reportFailure(t, f, "first", "crashed")
			offer(t, f, first)
			posts, m := f.dmPosts()
			second := reportFailure(t, f, "second", "crashed")
			if err := f.fe.reportEvent(context.Background(), second); err != nil {
				t.Fatal(err)
			}
			if refused {
				f.driver.Fail(fake.OpEdit, 1, surface.ErrRefused)
				if err := f.fe.flushReportOffers(context.Background()); err == nil {
					t.Fatal("edit not refused")
				}
			}
			prefix, _, _ := strings.Cut(strings.TrimPrefix(m.Choices[0].Token, reportSummaryToken), ":")
			s := surface.Selection{Author: fake.Person(owner), Ref: posts[0].Ref, Token: fmt.Sprintf("%s%s:%d", reportSummaryToken, prefix, second.Pos)}
			f.fe.Choice(s)
			f.fe.bg.Wait()
			if calls != 0 {
				t.Fatal("undelivered offer spent quota")
			}
			s.Token = m.Choices[0].Token
			f.fe.Choice(s)
			f.fe.bg.Wait()
			if calls != 1 {
				t.Fatal("still-delivered offer was lost")
			}
		})
	}
}
