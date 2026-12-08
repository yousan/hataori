package supervisor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/instance"
)

func TestQuietBudgetBoundaries(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	share := 0.25
	for _, tc := range []struct {
		name, now, until string
		from, to         int
		tokens           int64
	}{
		{"before", "2026-01-02T22:59:00-05:00", "", 23 * 60, 8 * 60, 250},
		{"below", "2026-01-02T23:00:00-05:00", "", 23 * 60, 8 * 60, 249},
		{"at", "2026-01-02T23:00:00-05:00", "2026-01-03T08:00:00-05:00", 23 * 60, 8 * 60, 250},
		{"after midnight", "2026-01-03T01:00:00-05:00", "2026-01-03T08:00:00-05:00", 23 * 60, 8 * 60, 250},
		{"end", "2026-01-03T08:00:00-05:00", "", 23 * 60, 8 * 60, 250},
		{"same day", "2026-01-03T10:00:00-05:00", "2026-01-03T12:00:00-05:00", 9 * 60, 12 * 60, 250},
		{"skipped end", "2026-03-08T01:30:00-05:00", "2026-03-08T03:00:00-04:00", 23 * 60, 2*60 + 30, 250},
		{"repeated end", "2026-11-01T01:45:00-04:00", "2026-11-01T02:00:00-05:00", 23 * 60, 2 * 60, 250},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := remindStore(t)
			b := &Budget{Core: c, Scope: "c1", Limits: Limits{Tokens: 1000}, QuietHoursShare: &share, QuietHours: &instance.QuietHours{From: tc.from, To: tc.to, Zone: zone}}
			now, _ := time.Parse(time.RFC3339, tc.now)
			got, err := b.quietBudget(context.Background(), Used{Now: now, Tokens: tc.tokens})
			want := time.Time{}
			if tc.until != "" {
				want, _ = time.Parse(time.RFC3339, tc.until)
			}
			if err != nil || !got.Equal(want) {
				t.Fatalf("hold %v, %v; want %v", got, err, want)
			}
		})
	}
}

func TestQuietBudgetHoldSurvivesMidnightAndRestart(t *testing.T) {
	c := remindStore(t)
	share := 0.25
	newBudget := func() *Budget {
		return &Budget{Core: c, Scope: "c1", Limits: Limits{Tokens: 1000}, QuietHoursShare: &share, QuietHours: &instance.QuietHours{From: 23 * 60, To: 8 * 60, Zone: time.UTC}}
	}
	now := time.Date(2026, 1, 2, 23, 30, 0, 0, time.UTC)
	end := time.Date(2026, 1, 3, 8, 0, 0, 0, time.UTC)
	for _, u := range []Used{{Now: now, Tokens: 250}, {Now: now.Add(time.Hour), Tokens: 0}, {Now: end.Add(-time.Minute), Tokens: 0}} {
		got, err := newBudget().quietBudget(context.Background(), u)
		if err != nil || !got.Equal(end) {
			t.Fatalf("hold at %v: %v %v", u.Now, got, err)
		}
	}
	for _, u := range []Used{{Now: end, Tokens: 250}, {Now: now.AddDate(0, 0, 1), Tokens: 249}} {
		got, err := newBudget().quietBudget(context.Background(), u)
		if err != nil || !got.IsZero() {
			t.Fatalf("stale hold at %v: %v %v", u.Now, got, err)
		}
	}
	b := newBudget()
	b.QuietHoursShare = nil
	if got, err := b.quietBudget(context.Background(), Used{Now: now, Tokens: 1000}); err != nil || !got.IsZero() {
		t.Fatalf("absent share: %v %v", got, err)
	}
}

func TestQuietBudgetDecimalThreshold(t *testing.T) {
	for _, tc := range []struct {
		share       float64
		total, used int64
		held        bool
	}{
		{0.07, 100, 6, false}, {0.07, 100, 7, true}, {0.25, 7, 1, false}, {0.25, 7, 2, true},
		{0, 100, 0, true}, {1, 9223372036854775807, 9223372036854775806, false},
		{1, 9223372036854775807, 9223372036854775807, true},
	} {
		c := remindStore(t)
		b := &Budget{Core: c, Scope: "c1", Limits: Limits{Tokens: tc.total}, QuietHoursShare: &tc.share, QuietHours: &instance.QuietHours{From: 23 * 60, To: 8 * 60, Zone: time.UTC}}
		got, err := b.quietBudget(context.Background(), Used{Now: time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC), Tokens: tc.used})
		if err != nil || !got.IsZero() != tc.held {
			t.Fatalf("%+v: hold %v, %v", tc, got, err)
		}
	}
}

// Reconstruct only days intersecting the active quiet span, using the same
// weighted, scoped usage accounting as ordinary admission. No earlier call
// to quietBudget has latched a hold in these cases.
func TestQuietBudgetReconstructsUnobservedCrossing(t *testing.T) {
	for _, tc := range []struct {
		name, now, usageAt, quietZone, scope, until string
		from, to                                    int
		input, cacheRead                            int64
	}{
		{"daily cap before quiet", "2026-01-03T00:00:00Z", "2026-01-02T22:00:00Z", "UTC", "c1", "2026-01-03T08:00:00Z", 23 * 60, 8 * 60, 1000, 0},
		{"share crossed without admission", "2026-01-03T01:00:00Z", "2026-01-02T23:30:00Z", "UTC", "c1", "2026-01-03T08:00:00Z", 23 * 60, 8 * 60, 0, 2500},
		{"cache reads below weighted share", "2026-01-03T01:00:00Z", "2026-01-02T23:30:00Z", "UTC", "c1", "", 23 * 60, 8 * 60, 0, 2490},
		{"another scope", "2026-01-03T01:00:00Z", "2026-01-02T23:30:00Z", "UTC", "c2", "", 23 * 60, 8 * 60, 1000, 0},
		{"previous quiet span excluded", "2026-01-03T23:30:00Z", "2026-01-02T23:30:00Z", "UTC", "c1", "", 23 * 60, 8 * 60, 1000, 0},
		{"quiet end", "2026-01-03T08:00:00Z", "2026-01-02T23:30:00Z", "UTC", "c1", "", 23 * 60, 8 * 60, 1000, 0},
		{"different quiet and accounting zones", "2026-01-03T00:00:00Z", "2026-01-02T22:00:00Z", "Asia/Tokyo", "c1", "2026-01-03T03:00:00Z", 8 * 60, 12 * 60, 250, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := remindStore(t)
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			usageAt, err := time.Parse(time.RFC3339, tc.usageAt)
			if err != nil {
				t.Fatal(err)
			}
			zone, err := time.LoadLocation(tc.quietZone)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Store.DB.Exec(`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, created_at, updated_at) VALUES (1, ?, 'sv', 'p', 'idle', 1, 'supervisor', 0, 0)`, tc.scope); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Store.DB.Exec(`INSERT INTO events (scope, thread, thread_id, time, kind, data) VALUES (?, '', 1, ?, 'usage', ?)`, tc.scope, usageAt.UnixMilli(), fmt.Sprintf(`{"session":1,"turn":1,"input":%d,"cache_read":%d}`, tc.input, tc.cacheRead)); err != nil {
				t.Fatal(err)
			}
			share := 0.25
			b := &Budget{Core: c, Scope: "c1", Clock: at(now), Zone: time.UTC, Limits: Limits{Tokens: 1000}, QuietHoursShare: &share, QuietHours: &instance.QuietHours{From: tc.from, To: tc.to, Zone: zone}}
			used, err := b.Used(context.Background())
			if err != nil || used.Tokens != 0 {
				t.Fatalf("new day's usage: %+v, %v", used, err)
			}
			var want time.Time
			if tc.until != "" {
				want, err = time.Parse(time.RFC3339, tc.until)
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := b.quietBudget(context.Background(), used)
			if err != nil || !got.Equal(want) {
				t.Fatalf("hold %v, %v; want %v", got, err, want)
			}
		})
	}
}
