package supervisor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// WindowPacer is an optional additional gate (#1813). Budget supplies the
// scope, trusted store, clock and durable keyed notice delivery. Existing
// budget admission and authority checks still run around this gate. As a
// Gate it goes after the Budget, so that it holds the Budget's exceptions too.
type WindowPacer struct {
	Budget *Budget
	Policy WindowPolicy
	// Account, when set, is the account whose windows are read. When it is
	// empty, it is the one the newest session of the scope's supervisor
	// thread last reported its limits from, as the session machine
	// recorded it.
	Account WindowAccount
	// Keep receipt lookup, pace evaluation and admission in one order across
	// tokens sharing this scope. The existing Budget still owns send grants.
	calls sync.Mutex
	// The reset each held window was last told with, so that jitter across
	// a grid line keeps its notice key.
	told       sync.Mutex
	toldResets map[windowInstance]toldReset
}

var _ Gate = (*WindowPacer)(nil)

func (p *WindowPacer) decision(ctx context.Context) (windowDecision, WindowAccount) {
	if p == nil || !p.Policy.Enabled {
		return windowDecision{}, WindowAccount{}
	}
	skip := func(why string) (windowDecision, WindowAccount) {
		// The gate is optional: unavailable evidence grants no authority, but
		// also imposes no new restriction. Never log source data or paths.
		p.Budget.Log.Info("supervisor window pace not applied", "scope", p.Budget.Scope, "reason", why)
		return windowDecision{}, WindowAccount{}
	}
	account := p.Account
	if account == (WindowAccount{}) {
		var err error
		if account, err = p.supervisorAccount(ctx); err != nil {
			return skip("window account unavailable")
		}
		if account == (WindowAccount{}) {
			return skip("no limits reported by the supervisor's session")
		}
	}
	observations, err := ReadWindowObservations(ctx, p.Budget.Core.Store.DB, account)
	if err != nil {
		return skip("window evidence unavailable")
	}
	d := p.Policy.evaluate(p.Budget.now(), observations)
	for _, why := range d.Skipped {
		p.Budget.Log.Info("supervisor window pace not applied", "scope", p.Budget.Scope, "reason", why)
	}
	return d, account
}

// supervisorAccount is the account of the newest session of the scope's
// supervisor thread, from its own limit reports: the zero account when it
// has no thread, no session, or reported none yet. An older session's
// account is not used: the supervisor may have moved to another login.
func (p *WindowPacer) supervisorAccount(ctx context.Context) (WindowAccount, error) {
	id, _, err := p.Budget.Core.SupervisorThread(ctx, p.Budget.Scope)
	if err != nil || id == 0 {
		return WindowAccount{}, err
	}
	var raw string
	err = p.Budget.Core.Store.DB.QueryRowContext(ctx, `SELECT limit_observations FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1`,
		int64(id)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && raw == "" {
		return WindowAccount{}, nil
	}
	if err != nil {
		return WindowAccount{}, err
	}
	// The session machine's private history: Machine, Agent and Directory
	// name the login the reports came from.
	var a WindowAccount
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return WindowAccount{}, err
	}
	if a.Machine == "" || a.Agent == "" {
		return WindowAccount{}, nil
	}
	return a, nil
}

// Admit leaves supervisor wakes alone under a soft pace hold. The hard stop
// holds every automatic wake, including hourly-budget exceptions. It does not
// intercept direct person input or interrupt any running turn.
func (p *WindowPacer) Admit(ctx context.Context, scope string, threads []Ended) ([]Ended, time.Time, error) {
	if p == nil || !p.Policy.Enabled {
		return threads, time.Time{}, nil
	}
	if scope != p.Budget.Scope {
		return nil, time.Time{}, control.ErrForbidden
	}
	d, account := p.decision(ctx)
	if d.WakeUntil.IsZero() {
		return threads, time.Time{}, nil
	}
	p.tell(ctx, d, account)
	p.Budget.Log.Info("supervisor wake held", "scope", scope, "reason", "provider window hard stop", "until", windowTime(d.WakeUntil))
	return nil, d.WakeUntil, nil
}

func (p *WindowPacer) tell(ctx context.Context, d windowDecision, account WindowAccount) {
	if p.Budget.Tell == nil {
		return
	}
	id, _, err := p.Budget.Core.SupervisorThread(ctx, p.Budget.Scope)
	if err == nil && id != 0 {
		text := fmt.Sprintf("The supervisor's provider window hard stop is reached: %s. Automatic wakes wait until %s on current evidence, then recheck; newer evidence or other budgets may extend the hold. Pending work is retained.",
			d.reason(p.Policy), windowTime(d.WakeUntil))
		err = p.Budget.Tell(ctx, id, p.noticeKey(d, account), text)
	}
	if err != nil {
		p.Budget.Log.Error("supervisor window pace: telling a person", "scope", p.Budget.Scope, "err", err)
	}
}

func (p *WindowPacer) noticeKey(d windowDecision, account WindowAccount) string {
	p.told.Lock()
	defer p.told.Unlock()
	if p.toldResets == nil {
		p.toldResets = map[windowInstance]toldReset{}
	}
	var windows []string
	for _, h := range d.Holds {
		if h.WakeUntil.IsZero() {
			continue
		}
		// A provider's reset time jitters by a second between fresh reports
		// of the same window. The key names the window by its reset rounded
		// to a grid finer than half its period, so jitter keeps the key while
		// the next window of the same name, a period later, gets a new one. In
		// one process a reset within the jitter of the one told keeps that
		// one's key even across a grid line; only a restart that meets such a
		// crossing can tell again.
		w := windowInstance{account, h.Name, h.Minutes}
		id := h.Name + "/" + windowResetGrid(h.Reset, h.Minutes).UTC().Format(time.RFC3339)
		if t, ok := p.toldResets[w]; ok && windowJitter(t.reset, h.Reset) {
			id = t.id
		}
		p.toldResets[w] = toldReset{h.Reset, id}
		windows = append(windows, id)
	}
	sort.Strings(windows)
	// Neither used percent nor observation expiry identifies a new window.
	// A refresh of an unchanged hard stop keeps the same durable notice key.
	identity, _ := json.Marshal(struct {
		Scope   string
		Account WindowAccount
		Windows []string
	}{p.Budget.Scope, account, windows})
	return fmt.Sprintf("hataori-window-stop-%x", sha256.Sum256(identity))
}

type windowInstance struct {
	account WindowAccount
	name    string
	minutes int64
}

type toldReset struct {
	reset time.Time
	id    string
}

// windowResetJitter is how far apart two reports of one window's reset may
// be; the session machine accepts a second (limitResetTolerance).
const windowResetJitter = 2 * time.Second

func windowJitter(a, b time.Time) bool {
	d := a.Sub(b)
	return d >= -windowResetJitter && d <= windowResetJitter
}

// windowResetGrid rounds a window's reset to a grid of half its period, at
// least a minute and at most an hour: two windows of one name reset at
// least a period apart, so they never share a grid point.
func windowResetGrid(reset time.Time, minutes int64) time.Time {
	grid := min(max(time.Duration(minutes)*time.Minute/2, time.Minute), time.Hour)
	return reset.Round(grid)
}

func windowTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func (p *WindowPacer) refuse(ctx context.Context) error {
	d, account := p.decision(ctx)
	if d.WorkersUntil.IsZero() {
		return nil
	}
	if !d.WakeUntil.IsZero() {
		p.tell(ctx, d, account)
	}
	why := d.reason(p.Policy)
	if p.Budget.Limits.Sends > 0 {
		u, err := p.Budget.Used(ctx)
		if err != nil {
			return err
		}
		if u.Sends >= p.Budget.Limits.Sends {
			d.WorkersUntil = latest(d.WorkersUntil, u.Hour.Add(time.Hour))
			why += fmt.Sprintf("; %d of %d sends and starts this hour", u.Sends, p.Budget.Limits.Sends)
		}
	}
	p.Budget.Log.Warn("control call refused", "op", "Send, Start or DeferredSend", "scope", p.Budget.Scope, "reason", "provider window pace", "until", windowTime(d.WorkersUntil))
	return fmt.Errorf("%s; new starts and sends wait until %s on current evidence, then recheck (newer evidence or other budgets may extend the hold): %w", why, windowTime(d.WorkersUntil), control.ErrForbidden)
}

// API decorates, never replaces, existing permission and budget checks. Receipt
// recovery still calls the underlying API, which validates the caller and key.
// Reminders and accepted deferred dispatch are deliberately not intercepted.
func (p *WindowPacer) API(api control.API) control.API {
	if p == nil || !p.Policy.Enabled {
		return api
	}
	return &windowLimited{API: api, pace: p}
}

type windowLimited struct {
	control.API
	pace *WindowPacer
}

func (a *windowLimited) Start(ctx context.Context, r control.StartRequest) (control.ThreadID, error) {
	a.pace.calls.Lock()
	defer a.pace.calls.Unlock()
	if r.Scope != a.pace.Budget.Scope {
		return 0, control.ErrForbidden
	}
	// Only an actually created thread is an accepted start. Proposal retries
	// retain the existing underlying semantics; they are not new authority.
	id, _, err := a.pace.Budget.Core.StartMade(ctx, r.Scope, r.Key, 0)
	if err != nil {
		return 0, err
	}
	if id == 0 {
		if err := a.pace.refuse(ctx); err != nil {
			return 0, err
		}
	}
	return a.API.Start(ctx, r)
}

func (a *windowLimited) Send(ctx context.Context, id control.ThreadID, key string, in control.Input, busy control.Busy) error {
	a.pace.calls.Lock()
	defer a.pace.calls.Unlock()
	to, accepted, err := a.pace.Budget.Core.SentTo(ctx, a.pace.Budget.Scope, key)
	if err != nil {
		return err
	}
	if !accepted || to != id {
		if err := a.pace.refuse(ctx); err != nil {
			return err
		}
	}
	return a.API.Send(ctx, id, key, in, busy)
}

func (a *windowLimited) DeferredSend(ctx context.Context, r control.DeferredSendRequest) (control.DeferredSend, error) {
	if r.Action != "queue" {
		return a.API.DeferredSend(ctx, r)
	}
	a.pace.calls.Lock()
	defer a.pace.calls.Unlock()
	find := r
	find.Action = "find"
	old, err := a.API.DeferredSend(ctx, find)
	if err != nil || old.State != "absent" {
		return old, err
	}
	if err := a.pace.refuse(ctx); err != nil {
		return control.DeferredSend{}, err
	}
	return a.API.DeferredSend(ctx, r)
}
