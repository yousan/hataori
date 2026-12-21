package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/placement"
	"github.com/yousan/hataori/internal/store"
)

const SubscriptionReason = "subscription login: only the owner may act"
const SubscriptionNotice = "This channel's agent runs on the owner's personal subscription, so only the owner can use it here."

// LoginAccount identifies the login used by an agent on one machine. An empty
// ConfigDir means that installation's configured default, never another machine.
type LoginAccount struct{ Machine, Agent, ConfigDir string }

// Subscriptions is installed by the daemon before serving any calls. Probe must
// positively establish shared billing; missing evidence fails closed. It never
// contains account data. Notifications are deduplicated across chat frontends.
type Subscriptions struct {
	Probe   func(context.Context, LoginAccount) bool
	Refused func(context.Context, string, string)
	mu      sync.Mutex
	told    map[string]bool
}

func (a *api) subscriptionExempt(scope string) bool {
	return a.c.Subscriptions == nil || (a.caller.Principal != "" && string(a.caller.Principal) == a.c.People.Owner()) ||
		a.caller.Webhook || a.caller.From == "supervisor:"+scope || strings.HasPrefix(a.caller.From, "plugin:")
}

func (a *api) subscriptionAccount(ctx context.Context, op, scope string, account LoginAccount) error {
	if a.subscriptionExempt(scope) {
		return nil
	}
	p := a.c.Subscriptions
	if p.Probe != nil && p.Probe(ctx, account) {
		return nil
	}
	return a.subscriptionRefused(ctx, op, scope, account)
}

func (a *api) subscriptionRefused(ctx context.Context, op, scope string, account LoginAccount) error {
	p := a.c.Subscriptions
	a.c.Log.Warn("control call refused", a.via("op", op, "scope", scope, "person", string(a.caller.Principal), "agent", account.Agent, "reason", SubscriptionReason)...)
	// A read or dashboard caller does not invent a chat destination. The daemon
	// callback selects the scope's configured surface, never caller-supplied data.
	key := scope + "\x00" + string(a.caller.Principal)
	p.mu.Lock()
	if p.told == nil {
		p.told = map[string]bool{}
	}
	tell := !p.told[key] && a.caller.From != ""
	if tell {
		p.told[key] = true
	}
	p.mu.Unlock()
	if tell && p.Refused != nil {
		p.Refused(ctx, scope, string(a.caller.Principal))
	}
	return fmt.Errorf("core: %s: %s: %w", op, SubscriptionReason, ErrForbidden)
}

func (a *api) subscriptionStart(ctx context.Context, op, scope, agent, machine string) error {
	_, err := a.subscriptionDestinations(ctx, op, scope, agent, machine)
	return err
}
func (a *api) subscriptionDestinations(ctx context.Context, op, scope, agent, machine string) (map[string]bool, error) {
	if a.subscriptionExempt(scope) {
		return nil, nil
	}
	if machine != "" || a.c.Placement == nil {
		return nil, a.subscriptionAccount(ctx, op, scope, LoginAccount{Machine: cmp.Or(machine, store.LocalMachine), Agent: agent})
	}
	allowed := map[string]bool{}
	sc := a.c.Scopes[scope]
	for key, m := range a.c.Placement.Machines {
		if sc.Machines != nil && !slices.Contains(sc.Machines, key) {
			continue
		}
		if m.Agents != nil && !slices.Contains(m.Agents, agent) {
			continue
		}
		if p := a.c.Subscriptions; p.Probe != nil && p.Probe(ctx, LoginAccount{Machine: key, Agent: agent}) {
			allowed[key] = true
		}
	}
	if len(allowed) == 0 {
		return nil, a.subscriptionRefused(ctx, op, scope, LoginAccount{Agent: agent})
	}
	return allowed, nil
}

// approvedDestinations narrows allowed, the machines a start may use for the
// caller (nil: any), to those the approver of the proposal it carries out may
// use. The caller of such a start is the proposer, often exempt from the
// subscription check; without this, approving it would start on a machine
// the approver may not start on (#2028).
func (a *api) approvedDestinations(ctx context.Context, scope, agent, machine string, allowed map[string]bool) (map[string]bool, error) {
	if a.approver == nil {
		return allowed, nil
	}
	by := a.c.As(*a.approver).(*api)
	approved, err := by.subscriptionDestinations(ctx, "Start", scope, agent, machine)
	if err != nil || approved == nil {
		return allowed, err
	}
	if allowed == nil {
		return approved, nil
	}
	both := map[string]bool{}
	for key := range approved {
		if allowed[key] {
			both[key] = true
		}
	}
	return both, nil
}

func filterSubscriptionMachines(observations map[string]placement.Observation, allowed map[string]bool) {
	if allowed == nil {
		return
	}
	for key, x := range observations {
		if !allowed[key] {
			x.Installed = false
			x.LoggedIn = false
			observations[key] = x
		}
	}
}

func (a *api) subscriptionThread(ctx context.Context, op, scope string, id control.ThreadID) error {
	return a.subscriptionThreadQuery(ctx, a.c.Store.DB, op, scope, id)
}
func (a *api) subscriptionThreadQuery(ctx context.Context, q querier, op, scope string, id control.ThreadID) error {
	if a.subscriptionExempt(scope) {
		return nil
	}
	var account LoginAccount
	var machine sql.NullString
	var raw string
	err := q.QueryRowContext(ctx, `SELECT t.machine,s.agent,s.spec FROM threads t JOIN sessions s ON s.id=(SELECT max(v.id) FROM sessions v WHERE v.thread_id=t.id) WHERE t.id=?`, id).Scan(&machine, &account.Agent, &raw)
	if err != nil {
		return readFailed(err)
	}
	if !machine.Valid {
		// A capacity-waiting start has no machine yet. Check its eligible accounts
		// without pretending it is local; this also permits API users to cancel it.
		return a.subscriptionStart(ctx, op, scope, account.Agent, "")
	}
	account.Machine = machine.String
	var state struct{ Spec struct{ ConfigDir string } }
	if raw != "" && json.Unmarshal([]byte(raw), &state) != nil {
		return a.subscriptionRefused(ctx, op, scope, LoginAccount{Agent: account.Agent})
	}
	account.ConfigDir = state.Spec.ConfigDir
	return a.subscriptionAccount(ctx, op, scope, account)
}
