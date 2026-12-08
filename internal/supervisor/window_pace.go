package supervisor

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
)

// WindowPolicy adds optional account-window pacing to the existing budget.
// Its zero value is off. The config supplies defaults for Margin and Stop.
type WindowPolicy struct {
	Enabled bool
	Margin  float64 // percentage points ahead of elapsed time
	Stop    float64 // hard stop strictly above this used percentage
}

const (
	DefaultWindowMargin = instance.DefaultWindowMargin
	DefaultWindowStop   = instance.DefaultWindowStop
)

// WindowObservation is the private, independently aged storage record written
// by the session machine. At and Every are milliseconds, not public API seconds.
// No field is borrowed from a sibling window or from the last report time.
type WindowObservation struct {
	Window    control.LimitWindow
	At, Every int64
}

type windowHold struct {
	Name                    string
	Minutes                 int64
	Used                    int
	Elapsed                 float64
	Reset, Expires, CatchUp time.Time
	WorkersUntil, WakeUntil time.Time
}

type windowDecision struct {
	WorkersUntil, WakeUntil time.Time
	Holds                   []windowHold
	Skipped                 []string
}

func (p WindowPolicy) validate() error {
	for _, setting := range []struct {
		name  string
		value float64
	}{{"window_margin", p.Margin}, {"window_stop", p.Stop}} {
		if math.IsNaN(setting.value) || math.IsInf(setting.value, 0) || setting.value < 0 || setting.value > 100 {
			return fmt.Errorf("%s must be between 0 and 100", setting.name)
		}
	}
	return nil
}

// evaluate is pure: a clock value and already normalized observations in, no
// effects out. Hard and soft holds never survive their own evidence's validity.
func (p WindowPolicy) evaluate(now time.Time, observations []WindowObservation) windowDecision {
	var d windowDecision
	if !p.Enabled {
		return d
	}
	if err := p.validate(); err != nil {
		d.Skipped = append(d.Skipped, "invalid window policy")
		return d
	}
	if len(observations) == 0 {
		d.Skipped = append(d.Skipped, "missing window observations")
	}
	for _, o := range observations {
		start, expires, why := windowValidity(now, o)
		if why != "" {
			d.Skipped = append(d.Skipped, why)
			continue
		}
		w := o.Window
		duration := time.Duration(w.Minutes) * time.Minute
		// Compute the catch-up instant using the decimal option exactly and
		// round up to a nanosecond: equality allows, never one instant early.
		catchUp := start.Add(paceOffset(duration, w.Used, p.Margin))
		h := windowHold{Name: w.Name, Minutes: w.Minutes, Used: w.Used,
			Elapsed: 100 * float64(now.Sub(start)) / float64(duration),
			Reset:   *w.Resets, Expires: expires, CatchUp: catchUp}
		if catchUp.After(now) {
			h.WorkersUntil = earliest(catchUp, expires, *w.Resets)
		}
		if float64(w.Used) > p.Stop {
			h.WakeUntil = earliest(expires, *w.Resets)
			h.WorkersUntil = latest(h.WorkersUntil, h.WakeUntil)
		}
		if h.WorkersUntil.IsZero() {
			continue
		}
		d.Holds = append(d.Holds, h)
		d.WorkersUntil = latest(d.WorkersUntil, h.WorkersUntil)
		d.WakeUntil = latest(d.WakeUntil, h.WakeUntil)
	}
	return d
}

func windowValidity(now time.Time, o WindowObservation) (start, expires time.Time, why string) {
	w := o.Window
	switch {
	case strings.TrimSpace(w.Name) == "":
		why = "missing window name"
	case w.Used < 0 || w.Used > 100:
		why = "invalid window percentage"
	case w.Minutes <= 0 || w.Minutes > math.MaxInt64/int64(time.Minute):
		why = "missing or invalid window duration"
	case w.Resets == nil || w.Resets.IsZero():
		why = "missing window reset"
	case o.At <= 0:
		why = "missing observation time"
	case o.Every <= 0 || o.Every > math.MaxInt64/int64(time.Millisecond):
		why = "missing or invalid observation validity"
	}
	if why != "" {
		return
	}
	at := time.UnixMilli(o.At)
	start = w.Resets.Add(-time.Duration(w.Minutes) * time.Minute)
	expires = at.Add(time.Duration(o.Every) * time.Millisecond)
	switch {
	case at.After(now):
		why = "future window observation"
	case !now.Before(expires):
		why = "stale window observation"
	case !now.Before(*w.Resets):
		why = "elapsed window reset"
	case now.Before(start) || at.Before(start) || !at.Before(*w.Resets):
		why = "observation outside the reported window"
	}
	return
}

func paceOffset(duration time.Duration, used int, margin float64) time.Duration {
	m, _ := new(big.Rat).SetString(strconv.FormatFloat(margin, 'f', -1, 64))
	r := new(big.Rat).Sub(big.NewRat(int64(used), 1), m)
	if r.Sign() <= 0 {
		return 0
	}
	r.Mul(r, big.NewRat(int64(duration), 100))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(r.Num(), r.Denom(), rem)
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return time.Duration(q.Int64())
}

func earliest(ts ...time.Time) time.Time {
	t := ts[0]
	for _, next := range ts[1:] {
		if next.Before(t) {
			t = next
		}
	}
	return t
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (d windowDecision) reason(p WindowPolicy) string {
	var parts []string
	for _, h := range d.Holds {
		part := fmt.Sprintf("%s %d%% used, %.2f%% elapsed + %g points margin", strings.Join(strings.Fields(h.Name), " "), h.Used, h.Elapsed, p.Margin)
		if !h.WakeUntil.IsZero() {
			part += fmt.Sprintf(", above %g%% hard stop", p.Stop)
		}
		parts = append(parts, part)
	}
	return "provider window pace: " + strings.Join(parts, "; ")
}
