package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestReportNewFailureLeavesUndeliverableGroup(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   fake.Op
		err  error
	}{
		{"ambiguous post", fake.OpPost, errors.New("timeout")},
		{"refused open", fake.OpOpenDirect, surface.ErrRefused},
		{"gone edit", fake.OpEdit, surface.ErrGone},
		{"refused edit", fake.OpEdit, surface.ErrRefused},
		{"other identity edit", fake.OpEdit, surface.ErrOtherIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := reportFront(t)
			ctx := context.Background()
			old := []control.Event{reportFailure(t, f, "first", "crashed")}
			if tc.op == fake.OpEdit {
				offer(t, f, old[0])
				old = append(old, reportFailure(t, f, "second", "crashed"))
			}
			if err := f.fe.reportEvent(ctx, old[len(old)-1]); err != nil {
				t.Fatal(err)
			}
			f.driver.Fail(tc.op, 1, tc.err)
			if err := f.fe.flushReportOffers(ctx); !errors.Is(err, tc.err) {
				t.Fatalf("delivery returned %v, want %v", err, tc.err)
			}
			db := f.fe.Outbox.Store.DB
			var oldID int64
			if err := db.QueryRow(`SELECT offer FROM report_failures WHERE pos=?`, old[0].Pos).Scan(&oldID); err != nil {
				t.Fatal(err)
			}
			postsBefore, _ := f.dmPosts()
			// A new front end has only durable receipts, not delivery memory.
			f.fe = &FrontEnd{Name: f.fe.Name, Driver: f.driver, Outbox: f.fe.Outbox, People: f.fe.People,
				Scopes: f.fe.Scopes, ReportDraft: f.fe.ReportDraft, Log: f.fe.Log}
			next := reportFailure(t, f, "next", "crashed")
			offer(t, f, next)
			var nextID int64
			if err := db.QueryRow(`SELECT offer FROM report_failures WHERE pos=?`, next.Pos).Scan(&nextID); err != nil {
				t.Fatal(err)
			}
			posts, _ := f.dmPosts()
			if nextID == oldID || len(posts) != len(postsBefore)+1 {
				t.Fatalf("new failure: old=%d new=%d posts=%d before=%d", oldID, nextID, len(posts), len(postsBefore))
			}
			message := posts[len(posts)-1].Message
			if !strings.Contains(message.Text, "1 failures") {
				t.Fatalf("new offer text=%q", message.Text)
			}
			latest := reportFailure(t, f, "latest", "crashed")
			offer(t, f, latest)
			// Replaying every old/new event must never move its offer mapping.
			for _, e := range append(old, next, latest) {
				offer(t, f, e)
				var got int64
				if err := db.QueryRow(`SELECT offer FROM report_failures WHERE pos=?`, e.Pos).Scan(&got); err != nil {
					t.Fatal(err)
				}
				want := nextID
				if e.Pos <= old[len(old)-1].Pos {
					want = oldID
				}
				if got != want {
					t.Fatalf("failure %d maps to %d, want %d", e.Pos, got, want)
				}
			}
			var oldCount, nextCount, groups int
			for _, q := range []struct {
				sql  string
				args []any
				out  *int
			}{
				{`SELECT count FROM report_offers WHERE id=?`, []any{oldID}, &oldCount},
				{`SELECT count FROM report_offers WHERE id=?`, []any{nextID}, &nextCount},
				{`SELECT count(*) FROM report_offers`, nil, &groups},
			} {
				if err := db.QueryRow(q.sql, q.args...).Scan(q.out); err != nil {
					t.Fatal(err)
				}
			}
			posts, _ = f.dmPosts()
			for _, call := range f.driver.Calls(f.dm()) {
				if call.Op == fake.OpEdit && call.Ref == posts[len(posts)-1].Ref {
					message = call.Message
				}
			}
			if groups != 2 || oldCount != len(old) || nextCount != 2 || len(posts) != len(postsBefore)+1 || !strings.Contains(message.Text, "2 failures") {
				t.Fatalf("groups=%d counts=%d/%d posts=%d text=%q", groups, oldCount, nextCount, len(posts), message.Text)
			}
		})
	}
}

func TestReportNewFailureJoinsTemporaryBackoffGroup(t *testing.T) {
	for _, op := range []fake.Op{fake.OpOpenDirect, fake.OpEdit} {
		t.Run(fmt.Sprint(op), func(t *testing.T) {
			f := reportFront(t)
			ctx := context.Background()
			now := time.Now()
			f.fe.Now = func() time.Time { return now }
			first := reportFailure(t, f, "first", "crashed")
			count := 1
			if op == fake.OpEdit {
				offer(t, f, first)
				first = reportFailure(t, f, "second", "crashed")
				count++
			}
			if err := f.fe.reportEvent(ctx, first); err != nil {
				t.Fatal(err)
			}
			f.driver.Fail(op, 1, errors.New("temporary"))
			if err := f.fe.flushReportOffers(ctx); err == nil {
				t.Fatal("expected temporary failure")
			}
			count++
			offer(t, f, reportFailure(t, f, "next", "crashed"))
			var groups, got int
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*),max(count) FROM report_offers`).Scan(&groups, &got); err != nil {
				t.Fatal(err)
			}
			if groups != 1 || got != count {
				t.Fatalf("temporary backoff split group: groups=%d count=%d want=%d", groups, got, count)
			}
			now = now.Add(10 * time.Second)
			if err := f.fe.flushReportOffers(ctx); err != nil {
				t.Fatal(err)
			}
			posts, message := f.dmPosts()
			if len(posts) != 1 || !strings.Contains(message.Text, fmt.Sprintf("%d failures", count)) {
				t.Fatalf("temporary recovery posts=%d text=%q", len(posts), message.Text)
			}
		})
	}
}
