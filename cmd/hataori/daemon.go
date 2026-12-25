package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/forge"
	"github.com/yousan/hataori/internal/holder/tmux"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/hostterm"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/plugin"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/window"
	"github.com/yousan/hataori/internal/wire"
	"github.com/yousan/hataori/internal/workspace"
)

// daemon runs the instance at root until ctx ends. Every error before it
// serves is one line, and so is the error of a chat front end that may not
// go on, which ends the daemon.
func daemon(ctx context.Context, root string, logOut io.Writer) (err error) {
	ctx, end := context.WithCancelCause(ctx)
	defer end(nil)
	defer func() {
		// What ctx ended made fail meanwhile is not the reason.
		var f daemonServiceError
		if errors.As(context.Cause(ctx), &f) {
			err = f.error
		}
	}()
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	in, err := instance.Open(abs)
	if err != nil {
		return err
	}
	defer in.Close()
	cfg := in.Config
	// Each plugin's manifest and grant are checked before anything starts
	// (design, section 7.3); the plugins start once the socket listens.
	var scopeKeys []string
	for _, s := range cfg.Scopes {
		scopeKeys = append(scopeKeys, s.Key)
	}
	grants, err := plugin.Load(cfg.Plugins, scopeKeys)
	if err != nil {
		return err
	}

	desktopLocal, err := desktopConfigureDefaults(ctx, abs, cfg)
	if err != nil {
		return err
	}
	adapters := map[string]agent.Adapter{}
	for name, settings := range cfg.Adapters {
		f, ok := agent.Lookup(name)
		if !ok {
			return fmt.Errorf("config: key %q: no agent adapter %q in this binary", "adapters."+name, name)
		}
		ad, err := f(settings)
		if err != nil {
			return err
		}
		adapters[name] = ad
	}
	if len(adapters) == 0 && !desktopLocal {
		return fmt.Errorf("config: key %q: name at least one agent adapter", "adapters")
	}
	if err := checkRepositoryEnvironment(cfg, adapters); err != nil {
		return err
	}
	agentName := cfg.Agent
	st, err := store.Open(ctx, abs)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := cfg.RestoreStoredScopes(ctx, st); err != nil {
		return err
	}
	// The scopes that name a supervisor (design, section 7.1). It runs on the
	// explicitly selected adapter, or the instance default.
	supervisors := map[string]supervisor.Scope{}
	for i, s := range cfg.Scopes {
		sv := s.Supervisor
		if sv == nil {
			continue
		}
		if sv.Agent != "" {
			if _, ok := adapters[sv.Agent]; !ok {
				return fmt.Errorf("config: key %q: no configured agent adapter %q", fmt.Sprintf("scopes[%d].supervisor.agent", i), sv.Agent)
			}
		}
		// Each entry must be an address a thread's workspace can be cloned
		// from, as an order's repo: must.
		var repos []supervisor.Repo
		for j, r := range sv.Repos {
			if err := workspace.CheckAddress(r.Address); err != nil {
				return fmt.Errorf("config: key %q: %v", fmt.Sprintf("scopes[%d].supervisor.repos[%d]", i, j), err)
			}
			repos = append(repos, supervisor.Repo{Address: r.Address, Forge: r.Forge})
		}
		supervisors[s.Key] = supervisor.Scope{ConversationsOnly: s.Unlisted, Agent: sv.Agent, Model: sv.Model, Effort: sv.Effort, Fallback: sv.Fallback, Instructions: sv.Instructions, Repos: repos,
			Autonomy: sv.Autonomy, Trusted: sv.TrustedAuthors,
			Limits:          supervisor.Limits{Turns: sv.TurnsPerHour, Sends: sv.SendsPerHour, Tokens: sv.TokensPerDay},
			QuietHoursShare: sv.QuietHoursShare,
			WindowPolicy:    windowPolicy(sv),
			RemindersMax:    sv.RemindersMax, Report: sv.Report, ReportEvery: sv.ReportEvery, Mention: sv.Mention, QuietHours: sv.QuietHours,
			Files: sv.Files, Conversations: sv.Conversations}
	}
	// The forges the supervisors read (design, section 7.1), each made from
	// its section with its token, read from config/, which stays in it.
	forges := make(map[string]forge.Forge, len(cfg.Forges))
	if len(cfg.Forges) > 0 {
		confDir, err := in.Root.OpenRoot("config")
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		names := make([]string, 0, len(cfg.Forges))
		for name := range cfg.Forges {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			factory, ok := forge.Lookup(name)
			if !ok {
				confDir.Close()
				return fmt.Errorf("config: key %q: no forge %q in this binary", "forges."+name, name)
			}
			f, err := factory(confDir, cfg.Forges[name])
			if err != nil {
				confDir.Close()
				return err
			}
			forges[name] = f
		}
		confDir.Close()
	}
	bindings := make([]store.MachineBinding, 0, len(cfg.Machines))
	for _, machine := range cfg.Machines {
		bindings = append(bindings, store.MachineBinding{Key: machine.Key, SSH: machine.SSH, Root: machine.Root})
	}
	if err := st.SyncMachines(ctx, bindings); err != nil {
		return err
	}
	lg := slog.New(slog.NewTextHandler(logOut, nil))
	// Before anything reads a thread: existing threads get their first
	// link, once (design, section 6.2).
	scopeClients := map[string]string{}
	for _, s := range cfg.Scopes {
		scopeClients[s.Key] = s.Client
	}
	if err := st.LinkThreads(ctx, scopeClients, lg); err != nil {
		return err
	}
	// Input revocation depends only on the loaded config, even if a
	// destination's driver is absent or can never verify its identity.
	if err := revokeUnservedInputs(ctx, st, cfg); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if cfg.OldForm {
		lg.Warn("config: owner and posters are ids, the old form; they are read as people (see docs/configuration.md)")
	}
	m := &session.Machine{Store: st, Typist: control.Principal(cfg.People.Owner()),
		LoginDir: func(name string, spec agent.Spec) string { return agent.LoginDir(adapters[name], spec) }}
	r := &runner.Runner{Store: st, Machine: m, Adapters: adapters,
		Host: host.Command{Path: exe, Args: []string{"host"}}, Root: abs, Log: lg, IdlePeriod: cfg.Idle,
		MaxResidentAgents: cfg.MaxResidentAgents,
		ContextBytes:      cfg.ContextBytes, Cols: uint16(cfg.TerminalCols), Rows: uint16(cfg.TerminalRows)}
	var closeLocal func()
	defer func() {
		r.Close()
		if closeLocal != nil {
			closeLocal()
		}
	}()
	r.RepositoryEnv = map[string]map[string]string{}
	for _, repo := range cfg.Repositories {
		r.RepositoryEnv[repo.URL] = repo.Env
	}
	connections, err := startMachineConnections(ctx, abs, cfg, st, r)
	if err != nil {
		return err
	}
	if connections != nil {
		defer connections.Close()
	}
	// The tmux windows hataori starts, with the "holder" key, are in tmux
	// sessions named after the instance, so that two never meet; and those
	// of windows people started are held with the same program.
	r.Tmux = &tmux.Holder{Hataori: exe, Prefix: "hataori-" + instanceTag(abs) + "-"}
	if cfg.Holder == instance.HolderTmux {
		r.Holder = runner.HolderTmux
	}
	if h := hooksFor(abs).tmuxServer; h != nil {
		r.Tmux.Server = h()
	}
	if h := hooksFor(abs).tmuxProgram; h != nil {
		r.Tmux.Tmux = h()
	}
	trust := map[string][]string{}
	for _, s := range cfg.Scopes {
		trust[s.Key] = s.TrustFiles
	}
	// The config's, and those the owner trusted from a blocked start; c is
	// made below, before any launch.
	var c *core.Core
	r.TrustFiles = func(ctx context.Context, scope, repo string) []string {
		files := slices.Clone(trust[scope])
		stored, err := c.TrustedFiles(ctx, scope, repo)
		if err != nil {
			lg.Error("reading the trusted files", "scope", scope, "err", err) // the config's alone
		}
		for _, f := range stored {
			if !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
		return files
	}

	scopes := map[string]core.Scope{}
	var keys []string
	for _, s := range cfg.Scopes {
		cs := core.Scope{Unlisted: s.Unlisted, Name: s.Name, Enabled: s.Enabled, Owner: s.Client, Agent: s.Agent, Model: s.Model, Effort: s.Effort, ShowIn: s.ShowIn, Machines: s.Machines,
			Fallback: scopeFallback(s)}
		if s.Supervisor != nil {
			cs.ConversationsAtOnce = s.Supervisor.ConversationsAtOnce
			cs.ConversationAgent = s.Supervisor.Agent
		}
		scopes[s.Key] = cs
		keys = append(keys, s.Key)
	}
	sort.Strings(keys)
	maker := workspace.Maker{Root: abs, Log: lg}
	// The only way the daemon removes a workspace (design, section 4.6).
	remover := daemonRemover(maker, cfg.Cleanup)
	agents := make(map[string]core.AgentDefaults, len(adapters))
	for name := range adapters {
		d := cfg.AgentDefaults[name]
		agents[name] = core.AgentDefaults{Model: d.Model, Effort: d.Effort}
	}
	c = &core.Core{Agents: agents, Store: st, Machine: m, Scopes: scopes, Owners: map[string]control.ScopeOwner{}, People: cfg.People,
		Workspaces: maker, Remover: remover, Restorer: remover, Records: r,
		Runner: r, Agent: agentName, Model: cfg.Model, Effort: cfg.Effort, Log: lg}
	if err := checkSupervisorFallbacks(cfg.Scopes, adapters, c); err != nil {
		return err
	}
	c.CanOmitProjectSettings = func(name string) bool { return agent.CanOmitProjectSettings(adapters[name]) }
	// An owner's switch hands off what a fallback move does (#2932).
	c.HandoffFacts = fallbackFacts(maker, forges, lg)
	for _, machine := range cfg.Machines {
		if machine.Key == instance.LocalMachine {
			c.LocalAgents = machine.Agents
		}
	}
	if err := configurePlacement(ctx, abs, cfg, c, r, grants, adapters); err != nil {
		return err
	}
	if desktopLocal {
		closeLocal, err = configureDesktopLocalTasks(ctx, abs, c, r)
		if err != nil {
			return err
		}
	}
	// Also for threads a supervisor started that the config no longer names.
	c.SupervisorOf = supervisor.StartedBy
	for _, s := range cfg.Scopes {
		if s.Supervisor != nil {
			// A person's input to a supervisor's thread that resumes its
			// conversation names the wakes it answered in conversations of
			// their own meanwhile (#676).
			c.Preface = supervisor.Answered
			break
		}
	}
	if h := hooksFor(abs).core; h != nil {
		h(c)
	}
	// Optional label observation failure does not stop recovery or startup.
	c.ObserveChannelNames(ctx)
	c.ObserveWorkerEffort(ctx)

	// The names hataori's own processes are told by, whose panes are never
	// typed into. Names that may be missing turn host input off.
	var own []string
	hostInput := cfg.HostInput
	if cfg.HostTerminals {
		var err error
		if own, err = ownNames(exe, os.Args[0]); err != nil && hostInput {
			lg.Error("host input is off: a pane that runs one of hataori's own processes might not be told from others", "err", err)
			hostInput = false
		}
	}

	// A thread whose scope is no longer in the config stays reachable to the
	// owner (section 6.2).
	left, err := c.LeftScopes(ctx)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		lg.Info("scopes with threads are not in the config: nothing starts there; only the owner reaches their threads", "scopes", left)
	}
	seen := slices.Concat(keys, left) // dashboardCaller gives a person only the config's

	// The dashboard is a client with a read-only Caller (section 7.2). It
	// listens before anything else serves, so a config it refuses stops the
	// daemon with the reason.
	var dash *dashboard.Server
	if err := configureLocalDashboardSetup(ctx, in.Root, cfg, st, c); err != nil {
		return err
	}
	if d := cfg.Dashboard; d != nil {
		dc := dashboard.Config{HostInput: hostInput, MayOperate: func(person string) bool {
			return c.MaySignIn(person) && dashboardCaller(abs, cfg.People, seen, cfg.HostTerminals, hostInput, person).May.Has(control.OpHostInput)
		}, MayAct: func(person string) bool {
			return c.MaySignIn(person) && dashboardCaller(abs, cfg.People, seen, cfg.HostTerminals, hostInput, person).May.Has(control.OpSend)
		}, AttachHost: attachHost, AttachIdle: cfg.HostInputIdle}
		if l := d.Local; l != nil {
			dc.Local = &dashboard.Local{Listen: l.Listen, URL: l.URL, Key: "dashboard."}
		}
		if w := d.Web; w != nil {
			dc.Web = &dashboard.Web{Listen: w.Listen, URL: w.URL, Proxy: w.Proxy, Key: w.Key}
			if w.TLSCert != "" {
				cert, err := loadCert(in.Root, w.Key, w.TLSCert, w.TLSKey)
				if err != nil {
					return err
				}
				dc.Web.TLS = &cert
			}
		}
		if d.OldForm {
			lg.Info("the config's dashboard section uses the old form, one listener: put the web listener's keys in \"dashboard.web\" and the loopback listener's address in \"dashboard.listen\"")
		}
		if dc.SessionKey, err = sessionKey(in.Root); err != nil {
			return err
		}
		dc.Root = in.Root // the passkeys, next to the session key
		dc.Now = hooksFor(abs).dashboardNow
		dc.Bind = dashboardBind
		// A session's requests are made as its person, while the core still
		// lets that person sign in.
		forPerson := func(person string) (control.API, bool) {
			if !c.MaySignIn(person) {
				return nil, false
			}
			return c.As(dashboardCaller(abs, cfg.People, seen, cfg.HostTerminals, hostInput, person)), true
		}
		dash, err = dashboard.Listen(dc, forPerson, lg)
		if err != nil {
			return err
		}
		defer dash.Close()
		c.SignIn = dash
		if h := hooksFor(abs).dashboardServer; h != nil {
			local := ""
			if dc.Local != nil {
				local = dc.Local.Listen
			}
			h(dash, local)
		}
	}

	configureDashboardMembers(c, dash)

	// The socket's connections are the owner's, and only they may make a
	// dashboard sign-in link, attach a terminal on the host, and close,
	// remove and reopen threads.
	// Trust and Untrust too, which the core honours for the owner only.
	// TakeIn and Release too: a release must work whatever the config says
	// now; a take-in without window reports finds no window.
	owner := control.OpRead | control.OpStart | control.OpSend | control.OpAnswer | control.OpStop | control.OpSignIn | control.OpAttach |
		control.OpClose | control.OpRemove | control.OpReopen | control.OpName | control.OpTakeIn | control.OpTrust
	owner |= control.OpSetup | control.OpDashboardDecision
	if cfg.HostTerminals { // off unless the config turns it on; only the owner gets it
		lister := &hostterm.Lister{Own: own}
		if h := hooksFor(abs).hostTerms; h != nil {
			h(lister)
		}
		var terms window.HostTerms = lister
		if h := hooksFor(abs).hostTermsSource; h != nil {
			terms = h
		}
		// The hooks of the plugin a person installed (hataori plugin)
		// report the sessions they started; the list of terminals shows
		// them, from memory only.
		// Without them the terminals are listed as before: a socket that
		// cannot be made, such as a directory under /tmp that another
		// user made first, does not stop the daemon.
		c.HostTerms = terms
		if reports, err := window.Listen(abs); err != nil {
			lg.Warn("window reports: not taken; panes show no session a person started", "err", err)
		} else {
			defer reports.Close()
			c.HostTerms = reports.Terms(terms)
			// A window that reported can be taken in as a thread (design,
			// section 4.8).
			c.Windows = reports
		}
		owner |= control.OpHost
		if hostInput { // off unless the config turns it on; only the owner gets it
			// Each instance's buffers have a name of their own, so that
			// one daemon's start never deletes another's.
			lister.Buffers = "hataori-input-" + instanceTag(abs) + "-"
			n, err := lister.DropLeftovers(ctx)
			if err != nil {
				return fmt.Errorf("host input: deleting the tmux buffers an earlier run left: %w", err)
			}
			if n > 0 {
				lg.Info("host input: deleted tmux buffers an earlier run left", "buffers", n)
			}
			c.HostInput, c.HostInputIdle, c.Stopping = lister, cfg.HostInputIdle, ctx.Done()
			if h := hooksFor(abs).hostInputSource; h != nil {
				c.HostInput = h
			}
			owner |= control.OpHostInput
			defer c.StopHostInput(15 * time.Second) // each end logged and its buffer deleted before the daemon exits
		}
	}
	// Validate/bind native transport before background workers start. HTTP
	// acceptance starts later, with the other dashboard serving goroutines.
	var native *nativeDashboard
	if enabled, _ := ctx.Value(nativeDashboardKey{}).(bool); enabled {
		identity, err := st.MainIdentity(ctx)
		if err != nil {
			return err
		}
		native, err = listenNativeDashboard(abs, identity, cfg, c, seen, hostInput, lg)
		if err != nil {
			return err
		}
		defer native.close()
	}
	srv, err := wire.Listen(abs, c.As(control.Caller{StartUnlisted: true, Principal: control.Principal(cfg.Owner), Scopes: seen, May: owner}), lg)
	if err != nil {
		return err
	}
	defer srv.Close()
	// A supervisor's connection is bound to its scope by a token (design,
	// section 7.1): each of its sessions gets one, and every launch of the
	// session is confined, with hataori's MCP server holding that token.
	// Each scope's budget (design, section 7.1): the waker's gate, and the
	// count of its sends and starts at the call. It tells a person in the
	// supervisor's chat thread, through the scope's chat front end, which
	// is set once the front ends are made.
	// And its loop guard (section 7.1), the waker's first gate.
	budgets := map[string]*supervisor.Budget{}
	guards := map[string]*supervisor.LoopGuard{}
	reminders := map[string]*supervisor.Reminders{}
	tells := map[string]func(ctx context.Context, id control.ThreadID, key, text string) error{}
	tellIn := map[string]func(ctx context.Context, id control.ThreadID, key, text string) error{} // by scope
	for _, s := range cfg.Scopes {
		if sv := s.Supervisor; sv != nil {
			client := s.Client
			tell := func(ctx context.Context, id control.ThreadID, key, text string) error {
				if t := tells[client]; t != nil {
					return t(ctx, id, key, text)
				}
				lg.Warn("supervisor: no chat front end to tell a person", "client", client, "text", text)
				return nil
			}
			tellIn[s.Key] = tell
			budgets[s.Key] = &supervisor.Budget{Core: c, Scope: s.Key, Zone: m.Zone, Log: lg,
				QuietHours: sv.QuietHours, QuietHoursShare: sv.QuietHoursShare,
				Limits: supervisor.Limits{Turns: sv.TurnsPerHour, Sends: sv.SendsPerHour, Tokens: sv.TokensPerDay}, Tell: tell}
			// Its provider window pace (#1813): at the call, around the
			// budget's count, and as the waker's last gate.
			if p := windowPolicy(sv); p.Enabled {
				b := budgets[s.Key]
				b.Window = &supervisor.WindowPacer{Budget: b, Policy: p}
			}
			reminders[s.Key] = supervisor.NewReminders(c, s.Key, sv.RemindersMax, lg)
			guards[s.Key] = &supervisor.LoopGuard{Core: c, Scope: s.Key, Cycles: sv.LoopCycles, Tell: tell, Log: lg}
		}
	}
	inputCopies := &attachments.Manager{Root: abs, Store: st, Referenced: c.CopyReferenced}
	c.Attachments = inputCopies
	sv := &supervisor.Sessions{Adapters: adapters, Core: c, Tokens: srv, Root: abs, Hataori: exe, Scopes: supervisors,
		Owner: control.Principal(cfg.Owner), Budgets: budgets, Reminders: reminders, Forges: forges, Log: lg,
		Docs: &supervisor.Docs{DB: st.DB, Log: lg}, Files: &supervisor.ScopeFiles{Store: st, Log: lg, Copies: inputCopies}}
	// A start a person approved as a supervisor's proposal is checked
	// against its scope's repos too, as they are now (#650).
	c.ApprovedStart = sv.CheckStart
	c.TurnContext = sv.TurnContext
	r.TurnContext = sv.TurnContext
	c.Deferred = &core.DeferredInputs{Core: c, Policy: sv.DeferredPolicy, Transport: r.DeferredTransport}
	r.Deferred = c.Deferred
	r.RevalidatePending = c.RevalidatePending
	r.PrepareInitial = c.PrepareInitial
	r.RevalidateInitial = c.RevalidateInitial
	// A test's token: of the scope's autonomy, or, for a scope that names no
	// supervisor, one that acts, as every token did before autonomy (#650).
	issueSupervisor := func(scope string) (string, error) {
		if _, ok := supervisors[scope]; !ok {
			return srv.Issue(sv.APIOf(scope, 0, supervisor.Act))
		}
		return srv.Issue(sv.API(scope, 0))
	}
	if h := hooksFor(abs).supervisor; h != nil {
		h(issueSupervisor, srv.Revoke)
	}
	// A plugin's connection is bound by a token to the caller its grant
	// makes (design, section 7.3), and to nothing it says itself. The
	// dispatcher of its hooks knows its connections by that binding, and
	// tells it plugin_started when it connects.
	hooks := plugin.NewDispatcher(grants, lg)
	c.PluginDashboard = hooks
	// The core runs the input hook points through it (#351), before any
	// input can come: nothing has served or recovered yet. Without plugins
	// it has none, and input goes as it did before hooks.
	if handles(grants, core.PointBeforeAgentRun, core.PointBeforePromptBuild) {
		c.Hooks = hooks
	}
	asPlugin := plugin.BindAs(c.As)
	srv.Peered = func(api control.API, p *wire.Peer) { hooks.Peered(api, p) }
	issuePlugin := func(id string) (string, error) {
		for _, g := range grants {
			if g.ID == id {
				return srv.Issue(asPlugin(g.Caller()))
			}
		}
		return "", fmt.Errorf("no plugin %q in the config", id)
	}
	if h := hooksFor(abs).plugin; h != nil {
		h(issuePlugin, srv.Revoke)
	}
	if h := hooksFor(abs).sessions; h != nil {
		h(sv)
	}
	r.Confine, r.Unconfine, r.ConfinedConfig = sv.Confine, sv.Unconfine, sv.Config
	r.SessionConfig, c.SelectFresh = sv.SessionConfig, sv.SelectFresh
	for scope := range supervisors {
		if name, ok := cfg.People.Resolve(supervisor.ID(scope)); !ok || !cfg.People.May(name, scope) {
			lg.Warn("the supervisor of a scope is no person of that scope: it may read its threads, but not send or start",
				"scope", scope, "id", supervisor.ID(scope))
		}
		if len(supervisors[scope].Repos) == 0 {
			lg.Warn("the scope lists no supervisor.repos: its supervisor starts no thread", "scope", scope)
		}
	}
	// Before anything reconnects or recovers: where each scope's waker
	// starts reading, the first time it has a supervisor, so that a turn end
	// written from here on wakes it.
	for scope := range supervisors {
		if err := supervisor.Begin(ctx, c, scope); err != nil {
			return err
		}
	}
	// Before the socket serves: the MCP servers of supervisor sessions that
	// kept running connect again with their tokens.
	if err := sv.Restore(ctx); err != nil {
		return err
	}
	// Resolve recovered attachments only after every driver is initialized.
	// The driver map is immutable before reconnect/recovery can read it.
	// The login relay (section 4.7). It starts flows only once a client of
	// the owner takes its updates: the chat front end sets Notify.
	lr := &relay.Relay{Store: st, Adapters: adapters, People: cfg.People, Off: !cfg.LoginRelay, Log: lg, Guard: []string{exe, "login-guard"}}
	var consentTracker *report.Tracker
	if cfg.ReportOffers {
		consentTracker, err = report.NewTracker(cfg.ReportDSN)
		if err != nil {
			return err
		}
	}
	if err := chat.ReconcileReportConsent(ctx, st, cfg.People, consentTracker); err != nil {
		return err
	}
	var fronts []*chat.FrontEnd
	if len(cfg.Drivers) > 0 {
		confDir, err := in.Root.OpenRoot("config")
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		defer confDir.Close()
		if fronts, err = frontEnds(abs, confDir, cfg, st, c, lr, lg); err != nil {
			return err
		}
		// The outbox runs message_sending through the plugins' dispatcher
		// (#352), and writes post_sent when a plugin may read it.
		postSent := slices.ContainsFunc(grants, func(g plugin.Grant) bool { return slices.Contains(g.Events, "post_sent") })
		for _, fe := range fronts {
			fe.DashboardURL = statusCardDashboardURL(cfg.Dashboard)
			fe.CheckCall = func(scope, from string) error {
				return c.CheckConversationCall(control.Caller{From: from, Scopes: []string{scope}, May: control.OpStart}, scope)
			}
			fe.Retry = sv.Retry
			fe.Converse = func(ctx context.Context, scope, thread, key, from, text string, at time.Time) (control.ThreadID, error) {
				return sv.Converse(ctx, supervisor.Call{Scope: scope, Thread: thread, Key: key, From: from, Text: text, Time: at})
			}
			tells[fe.Name] = fe.Notice
			if handles(grants, chat.PointMessageSending) {
				fe.Outbox.Hooks = hooks
			}
			fe.Outbox.PostSent = postSent
			for _, s := range cfg.Scopes {
				if s.Client == fe.Name {
					fe.Outbox.Scopes = append(fe.Outbox.Scopes, s.Key)
				}
			}
		}
	}
	sv.Tell = tellOwner(fronts)
	configureSubscriptions(c, r, adapters)
	stopSubscriptionNotices := startSubscriptionNotices(ctx, c, fronts, r)
	defer stopSubscriptionNotices()

	stopVersionNotices := startVersionNotices(ctx, r, fronts, 30*time.Second)
	defer stopVersionNotices()
	if err := r.Reconnect(ctx); err != nil {
		return err
	}
	// Reconnect established existing hosts and their authority above. New
	// workspace preparation must not delay the socket or chat frontends.
	// Cancel and join recovery before closing the runner or store.
	recoverCtx, recoverCancel := context.WithCancel(ctx)
	recoverDone := make(chan struct{})
	defer func() { recoverCancel(); <-recoverDone }()
	go func() {
		defer close(recoverDone)
		if err := c.Recover(recoverCtx); err != nil {
			if recoverCtx.Err() == nil {
				end(daemonServiceError{err})
			}
			return
		}
		c.RunPlacements(recoverCtx)
	}()
	// Pending switches retain their own caller and input receipts across recovery.
	switchCtx, switchCancel := context.WithCancel(ctx)
	switchDone := make(chan struct{})
	defer func() { switchCancel(); <-switchDone }()
	go func() { defer close(switchDone); c.RunAgentSwitches(switchCtx) }()
	configureDashboardAccessNotices(c, fronts)
	// The front ends end, and are waited for, before what they use is closed.
	feCtx, feCancel := context.WithCancel(ctx)
	var feDone sync.WaitGroup
	defer func() { feCancel(); feDone.Wait() }()
	var running atomic.Int32
	running.Store(int32(len(fronts)))
	for _, fe := range fronts {
		feDone.Add(1)
		go func() {
			defer feDone.Done()
			if err := fe.Run(feCtx); err != nil && feCtx.Err() == nil {
				// It returns only for what will not pass. A chat service that
				// does not take its settings ends only its own front end while
				// another one, or the desktop app's local work, goes on.
				if left := running.Add(-1); (left > 0 || desktopLocal) && errors.Is(err, surface.ErrMisconfigured) {
					lg.Error("this chat service is not used until it is fixed; everything else goes on", "client", fe.Name, "err", err)
					return
				}
				end(daemonServiceError{err})
			}
		}()
	}
	go func() {
		if err := lr.Run(ctx); err != nil {
			lg.Error("login relay", "err", err)
		}
	}()
	if len(supervisors) > 0 {
		// Each scope's supervisor thread, once; found again after a restart;
		// and its waker, which tells it what happened in its scope. They
		// end, and are waited for, before the store is closed.
		svCtx, svCancel := context.WithCancel(feCtx)
		var svDone sync.WaitGroup
		defer func() { svCancel(); svDone.Wait() }()
		svDone.Add(1)
		go func() {
			defer svDone.Done()
			sv.Start(svCtx)
		}()
		for _, s := range cfg.Scopes {
			if s.Supervisor == nil {
				continue
			}
			// The loop guard goes before the budget, so that the threads it
			// drops spend nothing.
			// The window pace goes after it, so that its hard stop holds the
			// budget's exceptions too.
			b := budgets[s.Key]
			gates := []supervisor.Gate{guards[s.Key], b}
			if b.Window != nil {
				gates = append(gates, b.Window)
			}
			w := &supervisor.Waker{Core: c, Scope: s.Key, Owner: control.Principal(cfg.Owner), Quiet: s.Supervisor.Quiet,
				WakeEvery: s.Supervisor.WakeEvery, OutputMax: s.Supervisor.OutputMax, ThreadsMax: s.Supervisor.ThreadsMax, Gates: gates, Budget: b, Log: lg,
				Files: sv, Tell: tellIn[s.Key], Sleep: r.SleepUnlessAsked, Reminders: reminders[s.Key]}
			// Each wake finds the current content of the scope's files in
			// docs/ (#640).
			scope := s.Key
			w.Before = func(ctx context.Context, thread control.ThreadID) { sv.CopyDocs(ctx, scope, thread) }
			if s.Supervisor.Fallback != nil {
				w.FallbackReady = func(ctx context.Context) (bool, error) { return sv.FallbackReady(ctx, scope) }
				w.FallbackStop = func(ctx context.Context) (bool, error) { return sv.FallbackStop(ctx, scope) }
				w.After = func(ctx context.Context) error { return sv.FallbackNotices(ctx, scope, tellIn[scope]) }
				w.MainAgent = cmp.Or(s.Supervisor.Agent, c.Agent)
			}
			if h := hooksFor(abs).waker; h != nil {
				h(w)
			}
			b.Clock = w.Clock // a test's clock, when it set one
			reminders[s.Key].Clock = w.Clock
			svDone.Add(1)
			go func() {
				defer svDone.Done()
				w.Run(svCtx)
			}()
			// Where the loop guard counts, the workspace HEADs of the
			// worker turns the supervisor starts are kept (#1739). They
			// change no count yet.
			if s.Supervisor.LoopCycles > 0 {
				o := &supervisor.HeadObserver{Core: c, Scope: s.Key, Log: lg}
				svDone.Add(1)
				go func() {
					defer svDone.Done()
					o.Run(svCtx)
				}()
			}
		}
	}
	{
		// Delivery recovery is independent of model wakes, and also runs when
		// the last configured supervisor was removed, to refuse old grants.
		deferredCtx, deferredCancel := context.WithCancel(ctx)
		deferredDone := make(chan struct{})
		defer func() { deferredCancel(); <-deferredDone }()
		go func() { defer close(deferredDone); c.Deferred.Run(deferredCtx) }()
	}
	{
		// What waits for a conversation's place. It ends, and is waited for,
		// before the store is closed.
		giveCtx, giveCancel := context.WithCancel(ctx)
		giveDone := make(chan struct{})
		defer func() { giveCancel(); <-giveDone }()
		go func() {
			defer close(giveDone)
			c.GiveWaiting(giveCtx)
		}()
	}
	{
		// What moves worker threads to their scope's fallback agent (#2144);
		// it returns at once when no scope has one. It ends, and is waited
		// for, before the store is closed.
		fbCtx, fbCancel := context.WithCancel(ctx)
		fbDone := make(chan struct{})
		defer func() { fbCancel(); <-fbDone }()
		fb := &core.WorkerFallbacks{Core: c, Facts: c.HandoffFacts, Log: lg}
		go func() {
			defer close(fbDone)
			fb.Run(fbCtx)
		}()
	}
	{
		// Removed threads' records left uncompressed, as by a crash in a
		// removal, are compressed once at start. It ends, and is waited
		// for, before the store is closed.
		recCtx, recCancel := context.WithCancel(ctx)
		recDone := make(chan struct{})
		defer func() { recCancel(); <-recDone }()
		go func() {
			defer close(recDone)
			if n, err := c.CompressRemoved(recCtx); err != nil && recCtx.Err() == nil {
				lg.Error("compressing removed threads' records", "threads", n, "err", err)
			}
		}()
	}
	if age := cfg.Cleanup.CloseAsleepAfter; age > 0 {
		passCtx, passCancel := context.WithCancel(ctx)
		passDone := make(chan struct{})
		defer func() { passCancel(); <-passDone }()
		go func() {
			defer close(passDone)
			closeAsleepPass(passCtx, c, age, lg)
		}()
	}
	if age := cfg.Cleanup.RemoveClosedAfter; age > 0 {
		// It ends, and is waited for, before the store is closed.
		passCtx, passCancel := context.WithCancel(ctx)
		passDone := make(chan struct{})
		defer func() { passCancel(); <-passDone }()
		go func() {
			defer close(passDone)
			removalPass(passCtx, c, age, lg)
		}()
	}
	{
		// It ends, and is waited for, before the daemon returns.
		purgeCtx, purgeCancel := context.WithCancel(ctx)
		purgeDone := make(chan struct{})
		defer func() { purgeCancel(); <-purgeDone }()
		go func() {
			defer close(purgeDone)
			purgePass(purgeCtx, remover, lg)
		}()
	}
	if native != nil {
		native.serve(ctx)
	}
	if dash != nil {
		go func() {
			if err := dash.Serve(ctx); err != nil {
				lg.Error("dashboard", "err", err)
			}
		}()
		for _, way := range []control.Way{control.WayLocal, control.WayWeb} {
			if u := dash.URL(way); u != "" {
				lg.Info("dashboard listens", "listener", string(way), "url", u)
			}
		}
	}
	// The plugins (design, section 7.3): started once the socket listens;
	// stopped, and waited for, before it closes.
	socket, err := wire.SocketPath(abs)
	if err != nil {
		return err
	}
	pr := &plugin.Runner{Grants: grants, State: filepath.Join(abs, "state"), Socket: socket, Speaks: wire.Version,
		Tokens: srv, As: asPlugin, Stopping: hooks.Stopping, Outages: st, Log: lg,
		ReadToken: func(file string) ([]byte, error) { return in.Root.ReadFile(filepath.Join("config", file)) },
		Tell: func(ctx context.Context, key, text string) error {
			var errs []error
			for _, fe := range fronts { // each tells once per key; one that told before posts nothing
				errs = append(errs, fe.TellOwner(ctx, key, text))
			}
			return errors.Join(errs...)
		}}
	if h := hooksFor(abs).runner; h != nil {
		h(pr)
	}
	// A plugin that forgot its token is refused, not made the owner: a
	// guard against the mistake, not confinement (section 7.3).
	srv.NotOwner = pr.PluginOf
	plCtx, plCancel := context.WithCancel(ctx)
	defer func() { plCancel(); pr.Wait() }()
	if err := pr.Start(plCtx); err != nil {
		return err
	}
	// The socket serves until the plugins have stopped, so that each is
	// told plugin_stopping on its connection; then it closes.
	serveCtx, serveCancel := context.WithCancel(context.WithoutCancel(ctx))
	defer serveCancel()
	go func() {
		select {
		case <-ctx.Done():
			pr.Wait()
		case <-serveCtx.Done():
		}
		serveCancel()
	}()
	lg.Info("hataori runs", "root", abs, "agent", agentName)
	err = srv.Serve(serveCtx)
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return nil
	}
	return err
}

// daemonServiceError is a background service error that ended the daemon.
type daemonServiceError struct{ error }

// removalPass runs the automatic removal pass until ctx ends: at the start
// and then every quarter of age, at least every second and at most every
// ten minutes.
// daemonRemover is the daemon's remover, set up by the config's cleanup
// section.
func daemonRemover(maker workspace.Maker, c instance.Cleanup) workspace.Remover {
	return workspace.Remover{Maker: maker, Disposable: c.Disposable, OtherRoots: c.OtherRoots,
		Retention: c.TrashRetention, Timeout: c.CheckTimeout, UnreadableIgnore: c.UnreadableIgnore}
}

// closeAsleepPass runs on startup and at least once every ten minutes.
func closeAsleepPass(ctx context.Context, c *core.Core, age time.Duration, lg *slog.Logger) {
	every := min(max(age/4, time.Second), 10*time.Minute)
	for {
		n, err := c.CloseAsleep(ctx, age)
		if err != nil && ctx.Err() == nil {
			lg.Error("close asleep pass", "err", err)
		}
		if n > 0 {
			lg.Info("close asleep pass", "closed", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func removalPass(ctx context.Context, c *core.Core, age time.Duration, lg *slog.Logger) {
	every := min(max(age/4, time.Second), 10*time.Minute)
	for {
		n, err := c.RemoveClosed(ctx, age)
		if err != nil && ctx.Err() == nil {
			lg.Error("removal pass", "err", err)
		}
		if n > 0 {
			lg.Info("removal pass", "removed", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// purgePass deletes the entries of trash/ older than the retention, as
// the removal named them, until ctx ends: at the start and then every
// quarter of the retention, at least every second and at most every ten
// minutes. Each deleted entry is logged; one that cannot be deleted is
// logged and tried again on the next pass.
func purgePass(ctx context.Context, rm workspace.Remover, lg *slog.Logger) {
	every := min(max(rm.Retention/4, time.Second), 10*time.Minute)
	if purgeEvery > 0 {
		every = purgeEvery
	}
	for {
		purged, err := rm.Purge()
		for _, p := range purged {
			lg.Info("trash purged", "entry", p)
		}
		if err != nil {
			lg.Error("trash purge", "err", err)
		}
		// Obsolete reflink checkout bases go through the same complete removal
		// proof and trash retention, away from workspace creation.
		retired, err := rm.RetireBases(ctx)
		for _, b := range retired {
			lg.Info("checkout base retired", "base", b)
		}
		if err != nil {
			lg.Warn("checkout base retirement", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// purgeEvery, when a test sets it, is the interval of the trash purge.
var purgeEvery time.Duration

// dashboardCaller is the Caller of a dashboard session of person: those of
// scopes that person may act in, every one for the owner (section 7.2).
// It reads; only the owner's also sends, answers, stops and chooses for a
// blocked start, as for `hataori attach` (giving a thread input from its
// tab, decided 2026-11-23). Only the owner reads the host's terminals, and only when the config
// turns them on; only the owner types into a host tmux pane, and only when
// the config turns host input on (the dashboard asks for a passkey check
// first on the web listener). root is the instance's, whose test hooks
// apply.
func dashboardCaller(root string, dir *people.Directory, scopes []string, hostTerminals, hostInput bool, person string) control.Caller {
	// Every call of a dashboard session says that it came through the
	// dashboard (design, section 7.2).
	caller := control.Caller{Principal: control.Principal(person), May: control.OpRead, Via: "dashboard"}
	for _, s := range scopes {
		if dir.May(person, s) {
			caller.Scopes = append(caller.Scopes, s)
		}
	}
	if person != "" && person == dir.Owner() {
		caller.May |= control.OpSend | control.OpAnswer | control.OpStop | control.OpAttach
		// The choices for a start that files blocked (#680).
		caller.May |= control.OpStart | control.OpTrust | control.OpClose
	}
	if hostTerminals && person == dir.Owner() {
		caller.May |= control.OpHost
		if hostInput {
			caller.May |= control.OpHostInput
		}
	}
	if h := hooksFor(root).dashboard; h != nil {
		h(&caller)
	}
	return caller
}

// attachHost attaches the dashboard's page to a session's terminal, as
// `hataori attach` attaches a terminal on the host.
func attachHost(socket string) (dashboard.TerminalInput, error) {
	a, err := host.Attach(socket)
	if err != nil {
		return nil, err
	}
	return hostAttachment{a}, nil
}

// hostAttachment is a host.Attachment as the dashboard uses it: keys in,
// and what the host sends read and dropped, since the page draws the
// terminal from its own stream.
type hostAttachment struct{ *host.Attachment }

func (h hostAttachment) Wait() error {
	for {
		if _, err := h.Next(); err != nil {
			return err
		}
	}
}

// dashboardBind, when the tests set it, opens the dashboard's listeners.
// They set it once, for every instance.
var dashboardBind func(network, address string) (net.Listener, error)

// instanceTag is a short name of the instance at root, the same in each
// run: the start of a hash of its absolute path.
func instanceTag(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:6])
}

// handles reports whether one of grants has a handler on one of points:
// without one, nothing calls the dispatcher, and nothing waits for it.
func handles(grants []plugin.Grant, points ...string) bool {
	for _, g := range grants {
		for _, h := range g.Hooks {
			if slices.Contains(points, h.Point) {
				return true
			}
		}
	}
	return false
}

// sessionKeyFile holds the key that signs dashboard sessions, so that a
// session outlives a restart. Removing it ends every session.
const sessionKeyFile = "state/dashboard-session.key"

// sessionKey reads the dashboard's session key, and makes it the first
// time. Whoever reads the key can make sessions, so a key file that others
// may read is refused, as the config is. The instance lock is held, so no
// other daemon makes it at the same time.
func sessionKey(root *os.Root) ([]byte, error) {
	f, err := root.OpenFile(sessionKeyFile, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return nil, fmt.Errorf("dashboard: %s: %w", sessionKeyFile, err)
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("dashboard: %s is not a regular file", sessionKeyFile)
		}
		if st.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("dashboard: %s is accessible to other users (mode %04o); run chmod 600 on it, or remove it to end every session", sessionKeyFile, st.Mode().Perm())
		}
		b, err := io.ReadAll(io.LimitReader(f, 1024))
		if err != nil {
			return nil, fmt.Errorf("dashboard: %s: %w", sessionKeyFile, err)
		}
		if len(b) < 32 {
			return nil, fmt.Errorf("dashboard: %s is shorter than 32 bytes: remove it to make a new one", sessionKeyFile)
		}
		return b, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	// Written whole under another name, then renamed, so that a crash
	// leaves no short key behind.
	tmp := sessionKeyFile + ".new"
	if err := root.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	f, err = root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	_, err = f.Write(key)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, sessionKeyFile)
	}
	if err != nil {
		root.Remove(tmp)
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	return key, nil
}

// windowPolicy is a scope's provider window pace (#1813); off unless its
// supervisor section sets window_pace.
func windowPolicy(sv *instance.Supervisor) supervisor.WindowPolicy {
	return supervisor.WindowPolicy{Enabled: sv.WindowPace, Margin: sv.WindowMargin, Stop: sv.WindowStop}
}

// supervisorPosts is what a scope's supervisor section says the chat front
// end does with its posts; the zero Posts without one.
func supervisorPosts(sv *instance.Supervisor) chat.Posts {
	if sv == nil {
		return chat.Posts{}
	}
	p := chat.Posts{Report: sv.Report, Every: sv.ReportEvery, Never: sv.Mention == instance.MentionNever}
	if q := sv.QuietHours; q != nil {
		p.Quiet = &chat.QuietHours{From: q.From, To: q.To, Zone: q.Zone}
	}
	return p
}

// frontEnds makes one chat front end for each surface driver the config
// names, in the binary's registry, and makes it the owner of the scopes
// whose client has the driver's name. Scopes of other clients keep no
// owner here.
func frontEnds(root string, confDir *os.Root, cfg *instance.Config, st *store.Store, c *core.Core, lr *relay.Relay, lg *slog.Logger) ([]*chat.FrontEnd, error) {
	tracker, err := report.NewTracker(cfg.ReportDSN)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range cfg.Drivers {
		names = append(names, name)
	}
	sort.Strings(names)
	var fronts []*chat.FrontEnd
	drivers := map[string]surface.Driver{} // filled before any front end runs
	for _, name := range names {
		f, ok := surface.Lookup(name)
		if !ok {
			return nil, fmt.Errorf("config: key %q: no surface driver %q in this binary", "drivers."+name, name)
		}
		d, err := f(confDir, cfg.Drivers[name])
		if err != nil {
			return nil, err
		}
		drivers[name] = d
		if w, ok := d.(surface.Warner); ok {
			for _, line := range w.Warnings() {
				lg.Warn(line, "client", name)
			}
		}
		scopes := map[string]chat.Scope{}
		for i, s := range cfg.Scopes {
			if s.Client != name {
				continue
			}
			setting := ""
			if !s.Unlisted && !s.FromApp {
				setting = scopeKey(i)
			}
			if a, ok := d.(surface.AppConfigured); ok && s.FromApp {
				a.ConfiguredByApp()
			}
			scopes[s.Key] = chat.Scope{Setting: setting, Unlisted: s.Unlisted, Enabled: s.Enabled, Calls: s.Calls, Repo: s.Repo, Language: s.Language, Conversations: s.Supervisor != nil && s.Supervisor.Conversations}
		}
		// What a supervisor's thread posts, for the scopes of every
		// client, as archive below.
		posts := map[string]chat.Posts{}
		for _, s := range cfg.Scopes {
			if s.Supervisor != nil {
				posts[s.Key] = supervisorPosts(s.Supervisor)
			}
		}
		// The scopes, of every client, whose chat threads are archived
		// while asleep, where the client opened them: a link here may show
		// another client's scope.
		archive := map[string]bool{}
		for _, s := range cfg.Scopes {
			if s.ArchiveWhenAsleep {
				archive[s.Key] = true
			}
		}
		// The language of the scopes of every client, as archive above.
		languages := map[string]string{}
		for _, s := range cfg.Scopes {
			languages[s.Key] = s.Language
		}
		// The channels of this client that may show other scopes' threads.
		showIn := map[string][]string{}
		for _, s := range cfg.Scopes {
			for _, e := range s.ShowIn {
				if client, channel, _ := strings.Cut(e, ":"); client == name {
					showIn[channel] = append(showIn[channel], s.Key)
				}
			}
		}
		progressLogs := map[string]bool{}
		progressModes := map[string]activity.Mode{}
		for _, s := range cfg.Scopes {
			progressLogs[s.Key] = s.ProgressLogs
			progressModes[s.Key] = s.ProgressLogMode
		}
		fe := &chat.FrontEnd{Name: name, Driver: d, API: c.As, Trigger: cfg.Trigger, People: cfg.People, Language: cfg.Language,
			Scopes: scopes, ShowIn: showIn, ArchiveWhenAsleep: archive, Supervisors: posts, Languages: languages, Supervisor: c.SupervisorThread, Log: lg.With("client", name), Instance: filepath.Base(root),
			Drivers:          func(client string) surface.Driver { return drivers[client] },
			Outbox:           &chat.Outbox{Store: st, Client: name, Driver: d, People: cfg.People, Log: lg.With("client", name), Repositories: confinedRepositoryLinks(cfg)},
			ProgressLogs:     progressLogs,
			ProgressLogModes: progressModes,
			FileDir:          filepath.Join(root, "state", "chat", name, "files"),
			FileRoots:        fileRoots(st, c.WorkspaceDir, root),
			ConfinedFiles:    c.Confined}
		if cfg.ReportOffers {
			fe.ReportTracker = tracker
			fe.ReportPrivacyNote = cfg.ReportPrivacyNote
			fe.ReportDraft = func(ctx context.Context, id int64, pos uint64) (report.Draft, uint64, error) {
				return report.LoadFailure(ctx, st.DB, id, pos, liveReportIdentity(c.Runner), reportIssueURL)
			}
			fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (d report.Draft, err error) {
				defer func() { summaryLoginLost(ctx, c.Machine, id, err, lg) }()
				if tracker != nil {
					return requestedTrackerSummary(ctx, root, cfg, st.DB, id, pos, liveReportIdentity(c.Runner), lg)
				}
				return requestedReportSummary(ctx, root, cfg, st.DB, id, pos, liveReportIdentity(c.Runner), lg)
			}
		}
		configureAnswerPolicies(fe, cfg)
		configureDashboardChat(fe, cfg)
		fe.AgentStatusChoices = c.SwitchChoices
		if cfg.LoginRelay {
			fe.Relay = lr
		}
		if cfg.Dashboard != nil && cfg.Dashboard.Web != nil {
			fe.SignInWay = control.WayWeb // a link asked for in chat (#259)
		}
		if h := hooksFor(root).frontEnd; h != nil {
			h(fe)
		}
		c.Owners[name] = fe
		fronts = append(fronts, fe)
	}
	if err := checkChatIDs(cfg, drivers, lg); err != nil {
		return nil, err
	}
	if len(fronts) > 0 {
		// The owner's direct messages: every front end hears the relay.
		lr.Notify = func(u relay.Update) {
			for _, fe := range fronts {
				fe.LoginUpdate(u)
			}
		}
	}
	if copies, ok := c.Attachments.(*attachments.Manager); ok {
		copies.Driver = func(client string) surface.Driver { return drivers[client] }
	} else {
		c.Attachments = &attachments.Manager{Root: root, Store: st, Referenced: c.CopyReferenced, Driver: func(client string) surface.Driver { return drivers[client] }}
	}
	return fronts, nil
}

// loadCert reads the web listener's certificate and key from the config
// directory; key is the prefix of their config keys.
func loadCert(root *os.Root, key, certFile, keyFile string) (tls.Certificate, error) {
	read := func(key, name string) ([]byte, error) {
		f, err := root.Open(filepath.Join("config", name))
		if err != nil {
			return nil, fmt.Errorf("config: key %q: %w", key, err)
		}
		defer f.Close()
		return io.ReadAll(f)
	}
	certPEM, err := read(key+"tls_cert", certFile)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM, err := read(key+"tls_key", keyFile)
	if err != nil {
		return tls.Certificate{}, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("config: keys %q and %q: %w", key+"tls_cert", key+"tls_key", err)
	}
	return cert, nil
}
