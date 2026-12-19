package supervisor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"time"
)

// quietBudget holds automatic wakes only. Counts still come from Used and
// follow the daemon's day; the span follows quiet_hours.zone. Persisting the
// end keeps a hold across midnight and restart without consuming wake evidence.
func (b *Budget) quietBudget(ctx context.Context, u Used) (time.Time, error) {
	q, share := b.QuietHours, b.QuietHoursShare
	if q == nil || share == nil || b.Limits.Tokens <= 0 {
		return time.Time{}, nil
	}
	zone := q.Zone
	if zone == nil {
		zone = time.Local
	}
	in := func(t time.Time) bool {
		t = t.In(zone)
		m := t.Hour()*60 + t.Minute()
		if q.From < q.To {
			return m >= q.From && m < q.To
		}
		return m >= q.From || m < q.To
	}
	if !in(u.Now) {
		return time.Time{}, nil
	}
	policy := fmt.Sprintf("%d/%g/%d/%d/%s", b.Limits.Tokens, *share, q.From, q.To, zone)
	var stored int64
	err := b.Core.Store.DB.QueryRowContext(ctx,
		`SELECT until FROM supervisor_quiet_budget_holds WHERE scope = ? AND policy = ?`, b.Scope, policy).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, fmt.Errorf("supervisor: quiet budget hold: %w", err)
	}
	if end := time.UnixMilli(stored).In(u.Now.Location()); err == nil && end.After(u.Now) {
		return end, nil
	}
	// Compare the configured decimal fraction exactly: for example 0.07 of
	// 100 is 7, not the next floating-point number above it. This also keeps
	// large int64 budgets from rounding a below-limit count up to the cap.
	fraction, ok := new(big.Rat).SetString(strconv.FormatFloat(*share, 'g', -1, 64))
	if !ok {
		return time.Time{}, errors.New("supervisor: invalid quiet budget share")
	}
	threshold := fraction.Mul(fraction, new(big.Rat).SetInt64(b.Limits.Tokens))
	reached := new(big.Rat).SetInt64(u.Tokens).Cmp(threshold) >= 0
	if !reached {
		// Admission need not run between quiet-hours start and midnight:
		// an existing daily hold can wait across that entire interval. Find
		// the active contiguous span and recover a threshold reached in any
		// earlier accounting day it overlaps. Daily usage is monotonic, so
		// each completed day's total proves whether that day's share was
		// reached during this span, including usage before the span began.
		start := u.Now.Truncate(time.Minute)
		for i := 0; i < 2*24*60; i++ {
			previous := start.Add(-time.Minute)
			if !in(previous) {
				break
			}
			start = previous
		}
		_, day := windows(start)
		_, today := windows(u.Now)
		for day.Before(today) {
			used, err := b.tokens(ctx, day)
			if err != nil {
				return time.Time{}, err
			}
			if new(big.Rat).SetInt64(used).Cmp(threshold) >= 0 {
				reached = true
				break
			}
			day = (Used{Day: day}).dayEnd()
		}
	}
	if !reached {
		return time.Time{}, nil
	}
	// Walk actual minutes, as the reporting quiet-hours span does, so skipped
	// and repeated wall times agree with the membership test above.
	end := u.Now.Truncate(time.Minute)
	for i := 0; i < 2*24*60; i++ {
		end = end.Add(time.Minute)
		if !in(end) {
			break
		}
	}
	_, err = b.Core.Store.DB.ExecContext(ctx, `INSERT INTO supervisor_quiet_budget_holds (scope, policy, until)
		VALUES (?, ?, ?) ON CONFLICT(scope) DO UPDATE SET policy = excluded.policy, until = excluded.until`, b.Scope, policy, end.UnixMilli())
	if err != nil {
		return time.Time{}, fmt.Errorf("supervisor: save quiet budget hold: %w", err)
	}
	return end, nil
}

// holdStoredQuietBudget rechecks an opt-in token gate for a persisted wake.
// Its key, text and carried evidence remain intact. An accepted send must
// finish its receipt lookup even when its turn used the remaining budget.
func (r *waking) holdStoredQuietBudget(ctx context.Context) (bool, error) {
	b := r.w.Budget
	if b == nil || b.QuietHoursShare == nil {
		return false, nil
	}
	if _, accepted, err := r.w.Core.SentTo(ctx, r.w.Scope, r.sending.key); err != nil || accepted {
		return false, err
	}
	u, err := b.Used(ctx)
	if err != nil {
		return false, err
	}
	what, kinds, until, err := b.over(ctx, u)
	if err != nil {
		return false, err
	}
	// Preserve the existing hourly exceptions and retry behavior: only the
	// daily token gate and its new quiet-hours share hold a stored wake here.
	if !slices.Contains(kinds, "tokens") && !slices.Contains(kinds, "quiet_tokens") {
		return false, nil
	}
	b.tell(ctx, u, what, kinds, until)
	r.until = until
	if r.later == nil {
		return r.hold(), nil
	}
	return until.After(r.w.clock().Now()), nil
}
