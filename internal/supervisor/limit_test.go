package supervisor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// The one notice of a stop says that it ended when its end has passed, as
// when a restart finds the stop stored, already ended, before its notice
// was posted (#1422).
func TestLimitNoticeOfAStopThatEnded(t *testing.T) {
	now := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		until time.Time
		want  string
	}{
		{"to come", now.Add(time.Hour), "The supervisor's agent reached its usage limit. It is not woken until 2026-12-04 06:00 UTC"},
		{"passed", now.Add(-time.Minute), "The supervisor's agent reached its usage limit, and its usage window reset at 2026-12-04 04:59 UTC"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var told []string
			r := &waking{w: &Waker{Clock: at(now), Tell: func(_ context.Context, _ control.ThreadID, key, text string) error {
				told = append(told, key+": "+text)
				return nil
			}}}
			if err := r.tellStop(context.Background(), 7, 3, c.until, true); err != nil {
				t.Fatal(err)
			}
			if len(told) != 1 || !strings.HasPrefix(told[0], LimitKeyPrefix+"7: "+c.want) {
				t.Fatalf("told %q, want one that begins %q", told, LimitKeyPrefix+"7: "+c.want)
			}
		})
	}
}
