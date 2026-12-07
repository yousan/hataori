package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// WindowPacer is an optional additional gate. Budget supplies the scope,
// trusted store, clock and durable keyed notice delivery. Existing budget
// admission and authority checks must still run around this gate.
type WindowPacer struct {
	Budget  *Budget
	Policy  WindowPolicy
	Account WindowAccount
	// Keep receipt lookup, pace evaluation and admission in one order across
	// tokens sharing this scope. The existing Budget still owns send grants.
	calls sync.Mutex
}

var _ Gate = (*WindowPacer)(nil)

func (p *WindowPacer) decision(ctx context.Context) windowDecision {
	if p == nil || !p.Policy.Enabled {
		return windowDecision{}
	}
	observations, err := ReadWindowObservations(ctx, p.Budget.Core.Store.DB, p.Account)
	if err != nil {
		// The gate is optional: unavailable evidence grants no authority, but
		// also imposes no new restriction. Never log source data or paths.
		p.Budget.Log.Info("supervisor window pace not applied", "scope", p.Budget.Scope, "reason", "window evidence unavailable")
		return windowDecision{}
	}
	d := p.Policy.evaluate(p.Budget.now(), observations)
	for _, why := range d.Skipped {
		p.Budget.Log.Info("supervisor window pace not applied", "scope", p.Budget.Scope, "reason", why)
	}
	return d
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
	d := p.decision(ctx)
	if d.WakeUntil.IsZero() {
		return threads, time.Time{}, nil
	}
	p.tell(ctx, d)
	return nil, d.WakeUntil, nil
}

// StoredWake rechecks only unaccepted delivery. Looking up an accepted key
// precedes evidence checks so recovery retains the original receipt and body.
// The caller must still send through the original authorized wake API.
func (p *WindowPacer) StoredWake(ctx context.Context, key string) (time.Time, error) {
	if p == nil || !p.Policy.Enabled {
		return time.Time{}, nil
	}
	_, accepted, err := p.Budget.Core.SentTo(ctx, p.Budget.Scope, key)
	if err != nil || accepted {
		return time.Time{}, err
	}
	_, until, err := p.Admit(ctx, p.Budget.Scope, nil)
	return until, err
}

func (p *WindowPacer) tell(ctx context.Context, d windowDecision) {
	if p.Budget.Tell == nil {
		return
	}
	id, _, err := p.Budget.Core.SupervisorThread(ctx, p.Budget.Scope)
	if err == nil && id != 0 {
		text := fmt.Sprintf("The supervisor's provider window hard stop is reached: %s. Automatic wakes wait until %s on current evidence, then recheck; newer evidence or other budgets may extend the hold. Pending work is retained.",
			d.reason(p.Policy), windowTime(d.WakeUntil))
		err = p.Budget.Tell(ctx, id, p.noticeKey(d), text)
	}
	if err != nil {
		p.Budget.Log.Error("supervisor window pace: telling a person", "scope", p.Budget.Scope, "err", err)
	}
}

func (p *WindowPacer) noticeKey(d windowDecision) string {
	var windows []string
	for _, h := range d.Holds {
		if !h.WakeUntil.IsZero() {
			windows = append(windows, h.Name+"/"+h.Reset.UTC().Format(time.RFC3339Nano))
		}
	}
	sort.Strings(windows)
	// Neither used percent nor observation expiry identifies a new window.
	// A refresh of an unchanged hard stop keeps the same durable notice key.
	identity, _ := json.Marshal(struct {
		Scope   string
		Account WindowAccount
		Windows []string
	}{p.Budget.Scope, p.Account, windows})
	return fmt.Sprintf("hataori-window-stop-%x", sha256.Sum256(identity))
}

func windowTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func (p *WindowPacer) refuse(ctx context.Context) error {
	d := p.decision(ctx)
	if d.WorkersUntil.IsZero() {
		return nil
	}
	if !d.WakeUntil.IsZero() {
		p.tell(ctx, d)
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
