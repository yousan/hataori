package main

import (
	"context"
	"crypto/rand"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/workerproto"
)

func configureSubscriptions(c *core.Core, r *runner.Runner, adapters map[string]agent.Adapter) {
	c.Subscriptions = &core.Subscriptions{Probe: func(ctx context.Context, account core.LoginAccount) bool {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if account.Machine != store.LocalMachine {
			remote, ok := r.Remotes[account.Machine]
			return ok && remote.SharedLogin != nil && remote.SharedLogin(ctx, account.Agent, account.ConfigDir)
		}
		ad := adapters[account.Agent]
		if ad == nil {
			return false
		}
		spec := agent.Spec{ConfigDir: account.ConfigDir}
		spec.ConfigDir = agent.LoginDir(ad, spec)
		h, err := ad.Probe(ctx, spec)
		return err == nil && ctx.Err() == nil && h.Installed && h.LoggedIn && !h.Unknown && h.SharedLogin
	}}
}

// othersReach says whether a person other than the owner may act on the
// threads of scope (runner.Runner.OthersReach). Subscription admission lets
// such a person in only through a shared login. A scope's own supervisor,
// a person whose only identity is that scope's supervisor, is exempt from
// admission, so it does not count; anyone else does, an automation
// annotation too, which exempts no caller.
func othersReach(d *people.Directory) func(string) bool {
	return func(scope string) bool {
		for _, name := range d.Of(scope) {
			if name == d.Owner() {
				continue
			}
			ids := d.Identities(name)
			if len(ids) > 0 && !slices.ContainsFunc(ids, func(id string) bool { return id != supervisor.ID(scope) }) {
				continue
			}
			return true
		}
		return false
	}
}

// One worker owns notification I/O so a refusal inside a transaction never
// reenters the store. The immutable callback is installed before serving chat.
func startSubscriptionNotices(ctx context.Context, c *core.Core, fronts []*chat.FrontEnd, r *runner.Runner) func() {
	type notice struct{ scope, person string }
	var mu sync.Mutex
	var pending []notice
	wake := make(chan struct{}, 1)
	c.Subscriptions.Refused = func(_ context.Context, scope, person string) {
		mu.Lock()
		pending = append(pending, notice{scope, person})
		mu.Unlock()
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	nctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	epoch := rand.Text()
	go func() {
		defer close(done)
		waitSubscriptionMachines(nctx, r)
		subscriptionStartupNotice(nctx, c, fronts)
		for {
			select {
			case <-nctx.Done():
				return
			case <-wake:
				mu.Lock()
				batch := pending
				pending = nil
				mu.Unlock()
				for _, n := range batch {
					for _, f := range fronts {
						if c.Scopes[n.scope].Owner == f.Name {
							if err := f.SubscriptionRefused(nctx, n.scope, "subscription:"+epoch+":"+n.person); err != nil && nctx.Err() == nil {
								c.Log.Warn("subscription notice failed", "scope", n.scope, "err", err)
							}
							break
						}
					}
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func subscriptionStartupNotice(ctx context.Context, c *core.Core, fronts []*chat.FrontEnd) {
	var lines []string
	scopes := make([]string, 0, len(c.Scopes))
	for s := range c.Scopes {
		scopes = append(scopes, s)
	}
	sort.Strings(scopes)
	for _, scope := range scopes {
		var names []string
		for _, name := range c.People.Of(scope) {
			if name == c.People.Owner() || c.People.Automation(name) {
				continue
			}
			// Without an explicit automation annotation, a chat identity may be
			// human. Neither a numeric ID nor missing human activity proves a webhook.
			human := false
			for _, f := range fronts {
				human = human || len(c.People.IDs(name, f.Name)) > 0
			}
			if human {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		name := c.Scopes[scope].Agent
		if name == "" {
			name = c.Agent
		}
		accounts := subscriptionScopeAccounts(c, scope, name)
		restricted := len(accounts) == 0
		for _, account := range accounts {
			if c.Subscriptions.Probe == nil || !c.Subscriptions.Probe(ctx, account) {
				restricted = true
				break
			}
		}
		if !restricted {
			continue
		}
		c.Log.Warn("subscription login restricts scope people", "scope", scope, "people", strings.Join(names, ", "), "agent", name)
		lines = append(lines, scope+": "+strings.Join(names, ", "))
	}
	text := ""
	if len(lines) > 0 {
		text = "On destinations with subscription or unverified logins, the listed non-owner people cannot perform human thread actions (for example start threads, send input, answer requests, stop work, close or remove threads, attach terminals or workers, or link threads); configured webhook and built-in automation callers retain their existing permissions.\nYou can accept this owner-and-automation-only access or use an API-billed login on the affected scope destinations to allow these people.\nPotentially restricted people (unclassified chat IDs are included):\n" + strings.Join(lines, "\n")
	}
	for _, f := range fronts {
		if len(c.People.IDs(c.People.Owner(), f.Name)) > 0 {
			if err := f.SubscriptionStartupNotice(ctx, text); err != nil && ctx.Err() == nil {
				c.Log.Warn("subscription owner notice failed", "err", err)
			}
			return
		}
	}
}

func subscriptionScopeAccounts(c *core.Core, scope, name string) []core.LoginAccount {
	sc := c.Scopes[scope]
	accounts := []core.LoginAccount{}
	if c.Placement == nil {
		accounts = append(accounts, core.LoginAccount{Machine: store.LocalMachine, Agent: name})
	} else {
		keys := make([]string, 0, len(c.Placement.Machines))
		for key := range c.Placement.Machines {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			m := c.Placement.Machines[key]
			if sc.Machines != nil && !slices.Contains(sc.Machines, key) {
				continue
			}
			if m.Agents != nil && !slices.Contains(m.Agents, name) {
				continue
			}
			accounts = append(accounts, core.LoginAccount{Machine: key, Agent: name})
		}
	}
	if sc.ConversationsAtOnce > 0 {
		name := sc.ConversationAgent
		if name == "" {
			name = c.Agent
		}
		accounts = append(accounts, core.LoginAccount{Machine: store.LocalMachine, Agent: name})
	}
	return accounts
}
func sharedWorkerLogin(ctx context.Context, ready bool, h workerproto.Health, received time.Time, name, dir string) bool {
	if ctx.Err() != nil || !ready || !h.Ready || time.Since(received) > 5*time.Second {
		return false
	}
	for _, a := range h.Agents {
		if a.Agent == name && a.Config == "default" && (dir == "" || dir == a.ConfigDir) {
			return a.Installed && a.Installation == "installed" && a.Login == "logged_in" && a.SharedLogin
		}
	}
	return false
}

// Give initial remote reconciliation a bounded chance before classifying unknown
// logins. Admission itself still fails closed while a connection is unavailable.
func waitSubscriptionMachines(ctx context.Context, r *runner.Runner) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		ready := true
		for _, remote := range r.Remotes {
			if remote.Connection == nil || !remote.Connection().Connected {
				ready = false
				break
			}
		}
		if ready {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
