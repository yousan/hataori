package supervisor

import (
	"context"
	"fmt"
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
			if err := r.tellStop(context.Background(), 7, 3, c.until, true, false); err != nil {
				t.Fatal(err)
			}
			if len(told) != 1 || !strings.HasPrefix(told[0], LimitKeyPrefix+"7: "+c.want) {
				t.Fatalf("told %q, want one that begins %q", told, LimitKeyPrefix+"7: "+c.want)
			}
		})
	}
}

// With a fallback configured that holds the stop, its notice promises no
// wake at the reset, nor, when the reset has already passed, a wake at
// once: the held stop ends only on a usage report that shows the fallback
// available or the main reopened. Without a fallback, the notices are as
// before (#2213).
func TestLimitNoticeOfAStopTheFallbackHolds(t *testing.T) {
	now := besideNow
	for _, c := range []struct {
		name     string
		until    time.Time
		known    bool
		fallback bool
		want     string
	}{
		{"held, to come", now.Add(time.Hour), true, true,
			"The supervisor's agent reached its usage limit. Its usage window is expected to reset at 2026-01-02 04:30 UTC, but that time alone does not wake it: its next wake waits for a usage report that shows its fallback agent available, or its main agent's usage window reopened."},
		{"held, passed", now.Add(-time.Minute), true, true,
			"The supervisor's agent reached its usage limit. Its usage window was expected to reset at 2026-01-02 03:29 UTC, but that time alone does not wake it: its next wake waits for a usage report that shows its fallback agent available, or its main agent's usage window reopened."},
		{"held, not reported", now.Add(-time.Minute), false, true,
			"The supervisor's agent reached its usage limit. It did not say when its usage window resets, and no wait alone wakes it: its next wake waits for a usage report"},
		{"no fallback, to come", now.Add(time.Hour), true, false,
			LimitStopped(now.Add(time.Hour), true)},
		{"no fallback, passed", now.Add(-time.Minute), true, false,
			LimitPassed(now.Add(-time.Minute), true)},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			db := remindStore(t)
			exec(t, db, fmt.Sprintf(`INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('c1', 5, 20, %d, %d, 1)`,
				c.until.UnixMilli(), map[bool]int{true: 1}[c.known]))
			var told []string
			w := &Waker{Core: db, Scope: "c1", Clock: limitClock{at(now)}, Log: db.Log, Tell: func(_ context.Context, _ control.ThreadID, key, text string) error {
				told = append(told, key+": "+text)
				return nil
			}}
			if c.fallback {
				w.FallbackStop = func(context.Context) (bool, error) { return true, nil }
			}
			// As after a restart that finds the stop stored and active.
			if err := newWaking(w).loadStop(ctx); err != nil {
				t.Fatal(err)
			}
			if len(told) != 1 || !strings.HasPrefix(told[0], LimitKeyPrefix+"20: "+c.want) {
				t.Fatalf("told %q, want one that begins %q", told, LimitKeyPrefix+"20: "+c.want)
			}
			if c.fallback && (strings.Contains(told[0], "It is not woken until") || strings.Contains(told[0], "It is woken again")) {
				t.Fatalf("the notice of a held stop promises a wake: %q", told[0])
			}
		})
	}
}

// A conversation told of a stop (#2019) gets the text of the own thread's
// notice, also when the fallback holds the stop: no wake at the reset is
// promised there either, and a reset that has passed does not leave the
// conversation without a notice (#2213).
func TestLimitHeldConversationNoticeIsTheOwnThreadsNotice(t *testing.T) {
	now := besideNow
	for _, c := range []struct {
		name  string
		until time.Time
	}{
		{"held, to come", now.Add(time.Hour)},
		{"held, passed", now.Add(-time.Minute)},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			db := remindStore(t)
			exec(t, db, fmt.Sprintf(`INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('c1', 5, 20, %d, 1, 1)`,
				c.until.UnixMilli()))
			exec(t, db, `INSERT INTO supervisor_held (scope, thread, principal, text, at) VALUES ('c1', 9, 'p', 'hello', 1)`)
			told := map[string]string{}
			w := &Waker{Core: db, Scope: "c1", Clock: limitClock{at(now)}, Log: db.Log,
				FallbackStop: func(context.Context) (bool, error) { return true, nil },
				Tell: func(_ context.Context, _ control.ThreadID, key, text string) error {
					told[key] = text
					return nil
				}}
			if err := newWaking(w).loadStop(ctx); err != nil {
				t.Fatal(err)
			}
			own, conv := told[LimitKeyPrefix+"20"], told[LimitKeyPrefix+"20-9"]
			if own == "" || conv == "" {
				t.Fatalf("told %q, want a notice in thread 5 and in conversation 9", told)
			}
			if conv != own {
				t.Fatalf("the conversation's notice differs from the own thread's:\n%q\n%q", conv, own)
			}
			if strings.Contains(conv, "It is not woken until") || strings.Contains(conv, "It is woken again") {
				t.Fatalf("the conversation's notice of a held stop promises a wake: %q", conv)
			}
		})
	}
}
