package chat

import (
	"context"
	"fmt"
	"github.com/yousan/hataori/internal/report"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestStoredScopeRejectsOrdersAndNonPersonButtons(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	sc := f.core.Scopes[channel]
	sc.Unlisted = true
	f.core.Scopes[channel] = sc
	f.fe.Scopes[channel] = Scope{Enabled: true, Unlisted: true}
	var turn uint64
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT pos FROM events WHERE thread_id=? AND kind='turn_started' ORDER BY pos DESC LIMIT 1`, int64(id)).Scan(&turn); err != nil {
		t.Fatal(err)
	}
	before := len(f.runner.all())
	f.runner.mu.Lock()
	beforeCalls := len(f.runner.calls)
	f.runner.mu.Unlock()
	f.deliver(chanConv, fake.Person(owner), "!go repo:https://example.com/r.git another")
	if len(f.runner.all()) != before {
		t.Fatal("order started in stored scope")
	}
	for _, author := range []surface.Author{fake.Bot(owner), fake.Webhook(owner)} {
		if err := f.fe.handle(f.driver.Inject(f.conv(id), author, "spoofed owner input")); err != nil {
			t.Fatal(err)
		}
		f.fe.Choice(surface.Selection{Ref: surface.MessageRef{Conv: f.conv(id), ID: "line"}, Author: author, Token: stopChoice(id, turn).Token})
	}
	f.runner.mu.Lock()
	stops := f.runner.stops
	calls := append([]string(nil), f.runner.calls...)
	f.runner.mu.Unlock()
	if stops != 0 || len(calls) != beforeCalls {
		t.Fatalf("non-person reached the agent: stops %d calls %v", stops, calls)
	}
	// The same id from a person can press the same button.
	f.fe.Choice(surface.Selection{Ref: surface.MessageRef{Conv: f.conv(id), ID: "line"}, Author: fake.Person(owner), Token: stopChoice(id, turn).Token})
	f.runner.mu.Lock()
	stops = f.runner.stops
	f.runner.mu.Unlock()
	if stops != 1 {
		t.Fatalf("owner person did not stop: %d", stops)
	}
}

func TestStoredScopeReportSummaryDMRequiresPerson(t *testing.T) {
	for _, author := range []surface.Author{fake.Bot(owner), fake.Webhook(owner)} {
		t.Run(fmt.Sprint(author.Kind), func(t *testing.T) {
			f := reportFront(t)
			sc := f.core.Scopes[channel]
			sc.Unlisted = true
			f.core.Scopes[channel] = sc
			f.fe.Scopes[channel] = Scope{Enabled: true, Unlisted: true}
			calls := 0
			f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
				calls++
				return report.Draft{}, nil
			}
			e := reportFailure(t, f, "unlisted-failure", "crashed")
			offer(t, f, e)
			posts, m := f.dmPosts()
			if len(posts) != 1 || len(m.Choices) != 1 || posts[0].Ref.Conv.Channel == channel {
				t.Fatalf("expected a delivered DM offer: %+v", posts)
			}
			s := surface.Selection{Author: author, Ref: posts[0].Ref, Token: m.Choices[0].Token}
			f.fe.Choice(s)
			f.fe.bg.Wait()
			var claims int
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_summary_requests`).Scan(&claims); err != nil {
				t.Fatal(err)
			}
			if calls != 0 || claims != 0 {
				t.Fatalf("non-person DM press claimed a summary: calls=%d claims=%d", calls, claims)
			}
			s.Author = fake.Person(owner)
			f.fe.Choice(s)
			f.fe.bg.Wait()
			if calls != 1 {
				t.Fatalf("person owner lost the same delivered choice: calls=%d", calls)
			}
		})
	}
}
