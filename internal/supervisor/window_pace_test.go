package supervisor

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Normalized policy examples, not invented provider payloads. A 100-minute
// window makes the independently specified elapsed/used percentages explicit.
func paceObservation(now time.Time, used int) WindowObservation {
	reset := now.Add(80 * time.Minute)
	return WindowObservation{Window: control.LimitWindow{Name: "account", Minutes: 100, Used: used, Resets: &reset},
		At: now.UnixMilli(), Every: int64((2 * time.Hour) / time.Millisecond)}
}

func defaultPace() WindowPolicy {
	return WindowPolicy{Enabled: true, Margin: DefaultWindowMargin, Stop: DefaultWindowStop}
}

func TestWindowPaceBoundaries(t *testing.T) {
	now := time.Date(2026, 1, 2, 23, 59, 30, 0, time.UTC)
	p := defaultPace()
	for _, tc := range []struct {
		used          int
		workers, wake time.Duration
	}{{24, 0, 0}, {25, 0, 0}, {26, time.Minute, 0}, {70, 45 * time.Minute, 0},
		{95, 70 * time.Minute, 0}, {96, 80 * time.Minute, 80 * time.Minute}} {
		d := p.evaluate(now, []WindowObservation{paceObservation(now, tc.used)})
		want := func(delta time.Duration) time.Time {
			if delta == 0 {
				return time.Time{}
			}
			return now.Add(delta)
		}
		if !d.WorkersUntil.Equal(want(tc.workers)) || !d.WakeUntil.Equal(want(tc.wake)) || len(d.Skipped) != 0 {
			t.Fatalf("used %d: %+v", tc.used, d)
		}
	}
	o := paceObservation(now, 70)
	catch := now.Add(45 * time.Minute)
	if d := p.evaluate(catch.Add(-time.Nanosecond), []WindowObservation{o}); !d.WorkersUntil.Equal(catch) {
		t.Fatal("released before equality", d)
	}
	if d := p.evaluate(catch, []WindowObservation{o}); !d.WorkersUntil.IsZero() {
		t.Fatal("held at equality", d)
	}
	// The hard stop remains after soft pace has caught up.
	o = paceObservation(now, 96)
	if d := p.evaluate(now.Add(79*time.Minute), []WindowObservation{o}); d.WakeUntil.IsZero() || d.WorkersUntil.IsZero() {
		t.Fatal("elapsed pace bypassed hard stop", d)
	}
}

func TestWindowPaceExpiresAtOwnValidity(t *testing.T) {
	now := besideNow
	for _, used := range []int{70, 96} {
		o := paceObservation(now, used)
		o.Every = 300000
		expires := now.Add(5 * time.Minute)
		d := defaultPace().evaluate(now, []WindowObservation{o})
		if !d.WorkersUntil.Equal(expires) || used == 96 && !d.WakeUntil.Equal(expires) {
			t.Fatal("hold outlives evidence", d)
		}
		if d = defaultPace().evaluate(expires.Add(-time.Nanosecond), []WindowObservation{o}); d.WorkersUntil.IsZero() {
			t.Fatal("expired before validity", d)
		}
		if d = defaultPace().evaluate(expires, []WindowObservation{o}); !d.WorkersUntil.IsZero() || !strings.Contains(strings.Join(d.Skipped, " "), "stale") {
			t.Fatal("validity boundary did not fail open", d)
		}
	}
}

func TestWindowPaceInvalidEvidence(t *testing.T) {
	now := besideNow
	for _, tc := range []struct {
		name   string
		change func(*WindowObservation)
	}{
		{"missing name", func(o *WindowObservation) { o.Window.Name = "" }},
		{"missing duration", func(o *WindowObservation) { o.Window.Minutes = 0 }},
		{"overflow duration", func(o *WindowObservation) { o.Window.Minutes = math.MaxInt64 }},
		{"missing reset", func(o *WindowObservation) { o.Window.Resets = nil }},
		{"elapsed reset", func(o *WindowObservation) { r := now; o.Window.Resets = &r }},
		{"missing age", func(o *WindowObservation) { o.At = 0 }},
		{"future", func(o *WindowObservation) { o.At = now.Add(time.Millisecond).UnixMilli() }},
		{"missing validity", func(o *WindowObservation) { o.Every = 0 }},
		{"overflow validity", func(o *WindowObservation) { o.Every = math.MaxInt64 }},
		{"invalid used", func(o *WindowObservation) { o.Window.Used = 101 }},
		{"negative used", func(o *WindowObservation) { o.Window.Used = -1 }},
		{"observation from prior period", func(o *WindowObservation) { o.At = now.Add(-21 * time.Minute).UnixMilli() }},
		{"future period", func(o *WindowObservation) { r := now.Add(101 * time.Minute); o.Window.Resets = &r }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := paceObservation(now, 99)
			tc.change(&o)
			d := defaultPace().evaluate(now, []WindowObservation{o})
			if !d.WorkersUntil.IsZero() || !d.WakeUntil.IsZero() || len(d.Skipped) != 1 {
				t.Fatal(d)
			}
		})
	}
	if d := defaultPace().evaluate(now, nil); len(d.Skipped) != 1 || !d.WorkersUntil.IsZero() {
		t.Fatal(d)
	}
}

func TestWindowPaceIndependentWindows(t *testing.T) {
	now := besideNow
	a, b := paceObservation(now, 96), paceObservation(now, 80)
	a.Window.Name, b.Window.Name = "short", "week"
	a.Every = 60000 // expires first, not the sibling's validity
	b.Every = 180000
	d := defaultPace().evaluate(now, []WindowObservation{a, b})
	if !d.WorkersUntil.Equal(now.Add(3*time.Minute)) || !d.WakeUntil.Equal(now.Add(time.Minute)) {
		t.Fatal("independent worker/wake recovery", d)
	}
	// A fresh sibling does not freshen the omitted old hard-stop observation.
	b.At = now.Add(time.Minute).UnixMilli()
	d = defaultPace().evaluate(now.Add(time.Minute), []WindowObservation{a, b})
	if !d.WakeUntil.IsZero() || d.WorkersUntil.IsZero() || len(d.Skipped) != 1 {
		t.Fatal("sibling renewed old window", d)
	}
	// Incomplete siblings cannot be assembled into one apparent observation.
	a.Window.Resets = nil
	b.Window.Minutes = 0
	d = defaultPace().evaluate(now.Add(time.Minute), []WindowObservation{a, b})
	if !d.WorkersUntil.IsZero() || len(d.Skipped) != 2 {
		t.Fatal("combined incompatible evidence", d)
	}
}

func TestWindowPaceOffAndDecimal(t *testing.T) {
	now := besideNow
	if d := (WindowPolicy{}).evaluate(now, []WindowObservation{paceObservation(now, 100)}); len(d.Skipped) != 0 || !d.WorkersUntil.IsZero() || !d.WakeUntil.IsZero() {
		t.Fatal("zero policy changed behavior", d)
	}
	p := defaultPace()
	p.Margin = 4.9
	o := paceObservation(now, 25)
	// 25 - 4.9 = 20.1 minutes from start, exactly six seconds from now.
	if d := p.evaluate(now, []WindowObservation{o}); !d.WorkersUntil.Equal(now.Add(6 * time.Second)) {
		t.Fatal("inexact decimal boundary", d)
	}
	for _, v := range []float64{-1, 101, math.Inf(1), math.NaN()} {
		p.Margin = v
		if p.validate() == nil {
			t.Fatal("accepted invalid margin", v)
		}
		p = defaultPace()
		p.Stop = v
		if p.validate() == nil {
			t.Fatal("accepted invalid stop", v)
		}
		p = defaultPace()
	}
}
