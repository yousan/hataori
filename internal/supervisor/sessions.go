package supervisor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/forge"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/version"
	"github.com/yousan/hataori/internal/workspace"
)

// TokenEnv is the environment variable that holds the token of `hataori
// mcp`'s connection. Sessions puts it in the supervisor's MCP config.
const TokenEnv = "HATAORI_TOKEN"

// MCPName is the name the supervisor's agent lists hataori's tools under.
const MCPName = "hataori"

// StartKey is the key of the Start that makes a scope's first supervisor
// thread; one that replaces a closed one is StartKey-after-<its number>. The
// core keeps a Start's key per scope, so a daemon that died during the
// Start gets the same thread from it instead of a second one.
const StartKey = "hataori-supervisor"

// FirstInput is the first message of a supervisor's thread. Its first line
// is the thread's title.
const FirstInput = "Supervisor of this channel\n" +
	"You are this channel's supervisor. Read your index note " + NotesIndex + ", and the notes it names when you need them, not all of notes/; " +
	"your files AGENTS.md, SOUL.md, USER.md and IDENTITY.md, those that are there; and what is in docs/. " +
	"Then reply with one line saying you are ready, in the language your files or your instructions ask for."

// DefaultEffort is the effort of a supervisor whose config names none.
const DefaultEffort = "high"

// TokenFile holds the token of a supervisor session, in its state
// directory, outside its own directory. A session keeps its token for its
// whole life (decision 1 of #267: a token per supervisor session): each
// launch of it gives its MCP server the same one, and the daemon binds it
// again after a restart, while the agent and its MCP server still run.
const TokenFile = "supervisor-token"

// Tokens binds connections of the control socket to a Caller: the daemon's
// wire.Server.
type Tokens interface {
	Issue(api control.API) (string, error)
	Restore(token string, api control.API) error
	Revoke(token string)
}

// Scope is a scope's supervisor, as the config names it.
type Scope struct {
	Agent        string                       // the selected adapter; the instance default when empty
	Model        string                       // the model; when empty, what the selected agent's model order gives a thread of the scope
	Effort       string                       // the effort; DefaultEffort when empty
	Fallback     *instance.SupervisorFallback // explicit alternative for its own thread
	Instructions string                       // the config's instructions, last in the config's layer (ConfigLayer)
	Repos        []Repo                       // the only repositories its Start may clone; none: it starts nothing
	// WorkerResearch is derived from loaded ordinary-worker adapter metadata,
	// independently of Agent, before assembling instructions/config digests.
	WorkerResearch    ResearchCapability
	ConversationsOnly bool // a stored, unlisted scope has no supervisor own thread
	// WorkerAgent is the agent a thread it starts runs when its start names
	// none, and WorkerAgents every agent a start may name (core's
	// WorkerAgents); derived like WorkerResearch.
	WorkerAgent  string
	WorkerAgents []string
	// Autonomy is Watch, Propose or Act: what its token's connection may
	// do on its own (Caller). It is read when the token is bound, at each
	// launch and after a restart.
	Autonomy string
	// Trusted are the logins whose text on a forge it is given though they
	// have no write access (supervisor.trusted_authors).
	Trusted []string
	// Limits are its budget, as the config's layer of its instructions
	// states them; the Budget enforces them.
	Limits          Limits
	QuietHoursShare *float64
	// WindowPolicy is its provider window pace (#1813), as the config's
	// layer states it; the Budget's Window enforces it.
	WindowPolicy WindowPolicy
	// RemindersMax is the most open reminders of the scope (#649), as the
	// config's layer states it; its Reminders enforce it.
	RemindersMax int
	// Report, ReportEvery, Mention and QuietHours are how the chat front
	// end posts its thread (#657), as the config's layer states them.
	Report      string
	ReportEvery time.Duration
	Mention     string
	QuietHours  *instance.QuietHours
	// Files are host paths copied into docs/ of its directory before each
	// launch of its session and before each wake (Docs).
	Files []string
	// Conversations lets Converse start conversations with it. One that
	// exists goes on without.
	Conversations bool
}

// Sessions is the supervisors' part of the daemon (design, section 7.1): it
// starts each scope's supervisor thread once, gives each launch of its
// sessions hataori's MCP server with the session's token, and binds the
// tokens of the sessions that kept running across a restart. It is a client
// inside the daemon: to the core the threads are ordinary threads started
// confined, and the token's connection an ordinary limited Caller.
type Sessions struct {
	// hostSource replaces OS reads in tests; production binds the local host.
	hostSource *hostStatusSource

	Adapters map[string]agent.Adapter // loaded adapters, for local confinement and account facts
	Core     *core.Core
	Tokens   Tokens
	Root     string            // the instance root, for `hataori mcp --root`
	Hataori  string            // the hataori binary that runs `hataori mcp`
	Scopes   map[string]Scope  // the scopes that name a supervisor, by key
	Owner    control.Principal // whose Start makes the threads: the instance's owner
	// Budgets are the scopes' budgets, by key: a scope's sends and starts
	// are counted, and refused over budget, on its token's connection.
	Budgets map[string]*Budget
	// Reminders are the reminders of the scopes that name a supervisor.
	Reminders map[string]*Reminders
	// Forges are the forges the daemon reads for its supervisors, by name
	// (Reads). Their tokens stay in them.
	Forges map[string]forge.Forge
	// Docs copies each scope's files into docs/ of its directory; nil for
	// none.
	Docs *Docs
	// Files answers the sessions' reads and writes of their scope's
	// directory (control.API.Files), in every autonomy; without it the core
	// answers them, as for anyone else.
	Files *ScopeFiles
	// Build is the running daemon's build, for the deployed read;
	// version.ReadBuild when nil.
	Build func() version.Build
	// Tell tells the instance's owner text, once for key, also across
	// restarts (the chat front ends' TellOwner): that a live supervisor
	// thread runs another agent than the config names (StartOne). Nil
	// tells nobody; the mismatch is still logged.
	Tell func(ctx context.Context, key, text string) error
	Log  *slog.Logger

	mu     sync.Mutex
	issued map[control.ThreadID]issued // by thread: the token of its newest session
	starts keyed                       // of the starts being made, by scope and key (asking)
}

type issued struct {
	session int64
	token   string
}

// tokenLen is the length of a token wire.Server.Issue makes: 32 random
// bytes in unpadded base64.
const tokenLen = 43

// Confine gives one launch of a confined session hataori's MCP server for
// the session's scope, with the session's token, and the supervisor's
// instructions: hataori's layer, the config's, then the user's files from
// the session's directory as they are now (Compose), each skipped one
// logged. It is the runner's Confine. A scope that names no supervisor, as
// after the operator removed it, gives none, and the launch fails.
func (s *Sessions) Confine(ctx context.Context, l runner.ConfinedLaunch) (runner.Confined, error) {
	sv, ok := s.Scopes[l.Scope]
	if !ok {
		return runner.Confined{}, fmt.Errorf("scope %q names no supervisor", l.Scope)
	}
	sv = s.researchScope(l.Scope, sv)
	kind, err := s.Core.Kind(ctx, l.Thread)
	if err != nil {
		return runner.Confined{}, err
	}
	if sv.ConversationsOnly && kind == control.KindSupervisor {
		return runner.Confined{}, fmt.Errorf("%w: scope %q has conversations only", ErrNoChat, l.Scope)
	}
	token, err := s.bind(ctx, l.Session, l.Thread, l.Scope, l.StateDir, true)
	if err != nil {
		return runner.Confined{}, err
	}
	files := ReadUserFiles(l.Dir)
	for _, f := range files {
		if f.Skipped != "" {
			s.Log.Warn("a user's file of the supervisor is not given", "scope", l.Scope, "session", l.Session, "file", f.Name, "reason", f.Skipped)
		}
	}
	if err := s.given(ctx, l.Session, l.Dir, files); err != nil {
		return runner.Confined{}, err
	}

	s.CopyDocs(ctx, l.Scope, l.Thread)
	return runner.Confined{
		MCP:          []agent.MCPServer{{Name: MCPName, Argv: s.mcp(l.Scope), Env: []string{TokenEnv + "=" + token}, Reports: true}},
		Instructions: Compose(sv, s.Forges, files),
	}, nil
}

// mcp is the command of the MCP server of scope's supervisor.
func (s *Sessions) mcp(scope string) []string {
	return []string{s.Hataori, "mcp", "--scope", scope, "--root", s.Root}
}

// Config is the model and the effort a launch of a session of agentName of
// scope's supervisor is given by the loaded config, and the digests of what
// else it is given, the user's files and the token apart. It is the
// runner's ConfinedConfig.
func (s *Sessions) Config(scope, agentName string) (runner.LaunchConfig, bool) {
	sv, ok := s.Scopes[scope]
	if !ok {
		return runner.LaunchConfig{}, false
	}
	sv = s.researchScope(scope, sv)
	model, effort := sv.Model, sv.Effort
	if agentName != cmp.Or(sv.Agent, s.Core.Agent) {
		model, effort = "", "" // section choices belong to the selected adapter
	}
	model, effort = s.Core.ModelOf(scope, agentName, model, cmp.Or(effort, DefaultEffort))
	digest := func(parts ...string) string {
		sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		return hex.EncodeToString(sum[:])
	}
	return runner.LaunchConfig{Model: model, Effort: effort, Parts: map[string]string{
		"hataori's instructions":    digest(Layer),
		"the config's instructions": digest(ConfigLayer(sv, s.Forges)),
		"MCP server":                digest(append([]string{MCPName}, s.mcp(scope)...)...),
	}}, true
}

// CopyDocs copies the files scope's supervisor lists into docs/ of the
// directory of its thread, before a launch of the thread's session or a
// wake (Docs.Copy). Nothing here stops the launch or the wake.
func (s *Sessions) CopyDocs(ctx context.Context, scope string, thread control.ThreadID) {
	if s.Docs == nil {
		return
	}
	dir, err := s.Core.WorkspaceDir(ctx, thread)
	if err != nil {
		s.Log.Error("supervisor docs: the thread's directory", "scope", scope, "thread", int64(thread), "err", err)
		return
	}
	s.Docs.Copy(ctx, dir, s.Scopes[scope].Files)
}

// bind binds the token of session, kept in its state directory, to the
// scope's supervisor Caller. With issue, a session without a token gets a
// new one; without, it is left without. The token of an older session of
// the same thread, as one a session replaced, is revoked, and an older
// session is bound none once a newer one is; nor is a closed session, as
// one whose start timed out and that was closed before its launch came
// here. Bindings and revocations go one at a time, so that the token of a
// thread's newest session, which Unconfine revokes once the session is
// closed, is the only one of the thread that is bound.
func (s *Sessions) bind(ctx context.Context, session int64, thread control.ThreadID, scope, stateDir string, issue bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Read with the lock held: a session closed after this is unbound by
	// its Unconfine, which waits for the lock.
	var state control.State
	if err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT state FROM sessions WHERE id = ?`, session).Scan(&state); err != nil {
		return "", fmt.Errorf("supervisor: session %d: %w", session, err)
	}
	if state == control.Closed || state == control.Removed {
		return "", fmt.Errorf("supervisor: session %d of thread %d is %s", session, int64(thread), state)
	}
	if issue {
		if _, err := s.Core.Store.DB.ExecContext(ctx, `UPDATE sessions SET tool_key = outside_key WHERE id = ?`, session); err != nil {
			return "", err
		}
	}
	var key string
	if err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT tool_key FROM sessions WHERE id = ?`, session).Scan(&key); err != nil {
		return "", err
	}
	api := s.apiOf(scope, thread, s.Scopes[scope].Autonomy, &key, session)
	old, had := s.issued[thread]
	if had && old.session > session {
		return "", fmt.Errorf("supervisor: session %d of thread %d: a newer one, %d, has the thread's token", session, int64(thread), old.session)
	}
	file := filepath.Join(stateDir, TokenFile)
	b, err := os.ReadFile(file)
	token := strings.TrimSpace(string(b))
	switch {
	case err == nil && len(token) == tokenLen:
		if err := s.Tokens.Restore(token, api); err != nil {
			return "", err
		}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", fmt.Errorf("supervisor: %w", err)
	case !issue:
		return "", nil
	default:
		// None yet, or one cut short by a daemon that died while it wrote
		// it, before any agent was started with it.
		if token, err = s.Tokens.Issue(api); err != nil {
			return "", err
		}
		if err := writeToken(file, token); err != nil {
			s.Tokens.Revoke(token)
			return "", err
		}
	}
	if s.issued == nil {
		s.issued = map[control.ThreadID]issued{}
	}
	s.issued[thread] = issued{session, token}
	if had && old.session < session && old.token != token {
		s.Tokens.Revoke(old.token)
	}
	return token, nil
}

// Unconfine revokes the token of thread, whose session was closed: that of
// the session, or of one it replaced when it was never launched itself.
// What still holds it reaches nothing, and its connections end. A newer
// session's token is left. The token stays in the session's state
// directory, and a launch of it, after a reopen, binds it again (Confine).
// It is the runner's Unconfine.
func (s *Sessions) Unconfine(thread control.ThreadID, session int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.issued[thread]; ok && i.session <= session {
		delete(s.issued, thread)
		s.Tokens.Revoke(i.token)
	}
}

// API is what the connection of scope's supervisor is bound to: its
// Caller, as the scope's autonomy makes it, with its sends and starts
// counted against the scope's budget, and its starts limited to the
// scope's repos (none for a scope that names no supervisor); under Watch
// they are refused, as asking to interrupt is, with a reason that names
// the mode.
func (s *Sessions) API(scope string, thread control.ThreadID) control.API {
	return s.APIOf(scope, thread, s.Scopes[scope].Autonomy)
}

// APIOf is API with autonomy instead of the scope's.
func (s *Sessions) APIOf(scope string, thread control.ThreadID, autonomy string) control.API {
	return s.apiOf(scope, thread, autonomy, nil, 0)
}

func (s *Sessions) apiOf(scope string, thread control.ThreadID, autonomy string, key *string, session int64) control.API {
	caller := Caller(scope, thread, autonomy)
	caller.ConversationKey = key
	sends := s.Scopes[scope].Limits.Sends
	if sends == 0 {
		sends = instance.DefaultSendsPerHour
	}
	caller.OutsideSends = sends / 2
	if caller.OutsideSends == 0 {
		caller.OutsideSends = -1
	}
	api := s.Core.As(caller)
	if m := s.Reminders[scope]; m != nil {
		api = &reminding{API: api, m: m, origin: reminderOrigin{thread: thread, key: key, limit: caller.OutsideSends}}
	}
	if b := s.Budgets[scope]; b != nil {
		api = b.API(api)
	}
	api = Repos(api, scope, s.Scopes[scope].Repos, s.Log)
	api = &asking{API: api, core: s.Core, scope: scope, thread: thread, keys: &s.starts, log: s.Log}
	api = Reads(api, scope, s.Scopes[scope].Repos, s.Forges, s.Scopes[scope].Trusted, s.Build, s.Log)
	if s.Files != nil {
		f := s.Files.api(api, scope, thread, s.Scopes[scope].Autonomy, session)
		f.key = key
		api = f
	}
	// Outside the file tools, whose own thread reads give nobody text.
	api = &reading{API: api, store: s.Core.Store, reader: thread, key: key}
	if autonomy == Watch {
		api = &watching{API: api, scope: scope, log: s.Log}
	}
	if _, ok := s.Scopes[scope]; !ok {
		return api
	}
	return &hostStatusAPI{API: api, scope: scope, thread: thread,
		root: s.Root, source: s.hostSource, store: s.Core.Store}
}

// writeToken writes token to file, readable by this user only, and syncs it.
func writeToken(file, token string) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("supervisor: %w", err)
	}
	_, err = f.WriteString(token + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("supervisor: %w", err)
	}
	return nil
}

// Restore binds the tokens of the confined sessions whose agent may still
// run, as after a daemon restart: their MCP servers connect again with the
// token they were started with. Call it before the control socket serves.
// A session of a scope that names no supervisor any more is not bound.
// Before that, it settles the writes that the daemon before this one died
// in.
func (s *Sessions) Restore(ctx context.Context) error {
	if s.Files != nil {
		if err := s.Files.Sweep(ctx); err != nil {
			return err
		}
	}
	live, err := s.Core.LiveConfined(ctx)
	if err != nil {
		return err
	}
	for _, l := range live {
		policy, ok := s.Scopes[l.Scope]
		if !ok {
			s.Log.Warn("a confined session of a scope that names no supervisor keeps no tools", "session", l.Session, "scope", l.Scope)
			continue
		}
		if policy.ConversationsOnly && l.Kind == control.KindSupervisor {
			s.Log.Warn("an own thread of an unlisted scope keeps no tools", "session", l.Session, "scope", l.Scope)
			continue
		}
		if _, err := s.bind(ctx, l.Session, l.Thread, l.Scope, runner.StateDir(s.Root, l.Session), false); err != nil {
			s.Log.Error("binding a supervisor's token again", "session", l.Session, "err", err)
		}
	}
	return nil
}

// Start starts the thread of each scope's supervisor, once: a scope whose
// thread exists already gets it back from the core by StartKey. A start
// that fails before the thread exists, as when the chat service did not
// open its chat thread, is tried again later until ctx ends; one the core
// refuses is logged and not tried again.
func (s *Sessions) Start(ctx context.Context) {
	var keys []string
	for k, policy := range s.Scopes {
		if policy.ConversationsOnly {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var wg sync.WaitGroup
	for _, scope := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for wait := time.Second; ; wait = min(2*wait, 5*time.Minute) {
				id, err := s.StartOne(ctx, scope)
				if err == nil || id != 0 || final(err) {
					if err != nil {
						s.Log.Error("supervisor not started", "scope", scope, "thread", int64(id), "err", ErrText(err))
					} else {
						s.Log.Info("supervisor's thread", "scope", scope, "thread", int64(id))
					}
					return
				}
				s.Log.Warn("supervisor not started; trying again", "scope", scope, "in", wait.String(), "err", ErrText(err))
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
		}()
	}
	wg.Wait()
}

// ErrNoChat: the scope's client runs no chat front end in this daemon, so
// there is no channel to open the supervisor's thread in.
var ErrNoChat = errors.New("the scope's client has no chat front end in this daemon")

// final reports whether a Start refused with err would be refused again.
func final(err error) bool {
	return errors.Is(err, control.ErrForbidden) || errors.Is(err, core.ErrDisabled) || errors.Is(err, core.ErrKindKey) ||
		errors.Is(err, ErrNoChat) || stoppedByPlugin(err) ||
		errors.Is(err, control.ErrUnknownEffort) || errors.Is(err, context.Canceled)
}

// stoppedByPlugin reports whether a plugin's handler stopped the input of
// err; one that failed, such as a plugin not connected yet, did not, and
// the input is tried again.
func stoppedByPlugin(err error) bool {
	var s *control.Stopped
	return errors.As(err, &s) && !s.Failed
}

// ErrText is err as a log line shows it: a plugin's stop without its
// reason, which may quote the input.
func ErrText(err error) string {
	var s *control.Stopped
	if errors.As(err, &s) && !s.Failed {
		return fmt.Sprintf("the plugin %s stopped the input at %s", s.Plugin, s.Point)
	}
	return err.Error()
}

// StartOne starts the supervisor's own thread of scope, or returns the one
// it has (core.Core.SupervisorThread), unless a person closed or removed
// it, which a new one then replaces. One that failed is kept, and
// logged: closing it is how a person asks for a new one. A thread whose
// session failed to start is returned with the error.
func (s *Sessions) StartOne(ctx context.Context, scope string) (control.ThreadID, error) {
	sv, ok := s.Scopes[scope]
	if !ok {
		return 0, fmt.Errorf("supervisor: scope %q names no supervisor", scope)
	}
	if sv.ConversationsOnly {
		return 0, fmt.Errorf("%w: scope %q has conversations only", ErrNoChat, scope)
	}
	// The scope's directory is decided before anything else, so that a
	// thread that exists now, from before scopes had one, gives its own.
	dir, err := s.Dir(ctx, scope)
	if err != nil {
		return 0, err
	}
	last, state, err := s.Core.SupervisorThread(ctx, scope)
	if err != nil {
		return 0, err
	}
	key := StartKey
	switch {
	case last != 0 && state != control.Closed && state != control.Removed:
		if state == control.Failed {
			s.Log.Warn("the supervisor's thread failed; close it, and the next start of the daemon opens a new one",
				"scope", scope, "thread", int64(last))
		}
		s.checkAgent(ctx, scope, last)
		return last, nil
	case last != 0:
		key = fmt.Sprintf("%s-after-%d", StartKey, last)
	}
	if _, ok := s.Core.Owners[s.Core.Scopes[scope].Owner]; !ok {
		return 0, fmt.Errorf("supervisor: scope %q: %w", scope, ErrNoChat)
	}
	caller := control.Caller{Principal: s.Owner, Scopes: []string{scope}, May: control.OpRead | control.OpStart}
	return s.Core.StartConfined(ctx, caller, control.StartRequest{Key: key, Scope: scope, Agent: sv.Agent,
		Input: control.Input{Text: FirstInput}, Model: sv.Model, Effort: cmp.Or(sv.Effort, DefaultEffort)},
		control.KindSupervisor, core.InDir(dir))
}

// Dir returns the directory of scope's supervisor threads (design, section
// 7.1, "Its directory and its notes"), recorded in the store the first time
// it is asked for: the directory of the newest of the supervisor's own
// threads of the scope that has one, so that what it holds carries on, else a new one in
// <root>/confined/ named from the scope's key (workspace.ScopePath). Every
// supervisor thread of the scope started from then on starts in it; nothing
// here makes, empties or removes it.
func (s *Sessions) Dir(ctx context.Context, scope string) (string, error) {
	db := s.Core.Store.DB
	var dir string
	err := db.QueryRowContext(ctx, `SELECT dir FROM supervisor_dirs WHERE scope = ?`, scope).Scan(&dir)
	if err == nil {
		return dir, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("supervisor: the directory of %q: %w", scope, err)
	}
	err = db.QueryRowContext(ctx, `SELECT workspace FROM threads WHERE scope = ? AND kind = ? AND workspace != ''
		ORDER BY id DESC LIMIT 1`, scope, string(control.KindSupervisor)).Scan(&dir)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		dir = workspace.ScopePath(s.Root, scope)
	case err != nil:
		return "", fmt.Errorf("supervisor: the directory of %q: %w", scope, err)
	case filepath.Dir(filepath.Clean(dir)) != filepath.Join(s.Root, workspace.ConfinedDir):
		// The workspace maker would refuse it for every thread from now on.
		s.Log.Warn("the supervisor's last thread has its directory elsewhere; the scope gets a new one",
			"scope", scope, "was", dir)
		dir = workspace.ScopePath(s.Root, scope)
	}
	res, err := db.ExecContext(ctx, `INSERT INTO supervisor_dirs (scope, dir) VALUES (?, ?) ON CONFLICT (scope) DO NOTHING`, scope, dir)
	if err != nil {
		return "", fmt.Errorf("supervisor: the directory of %q: %w", scope, err)
	}
	if n, _ := res.RowsAffected(); n == 1 {
		s.Log.Info("the scope's supervisor directory", "scope", scope, "dir", dir)
		return dir, nil
	}
	if err := db.QueryRowContext(ctx, `SELECT dir FROM supervisor_dirs WHERE scope = ?`, scope).Scan(&dir); err != nil {
		return "", fmt.Errorf("supervisor: the directory of %q: %w", scope, err)
	}
	return dir, nil
}

// DeferredPolicy returns current trusted policy without database I/O. The core
// resolves the configured person again inside the eventual acceptance.
func (s *Sessions) DeferredPolicy(scope string, thread control.ThreadID) (control.Caller, []string, error) {
	sc, ok := s.Scopes[scope]
	if !ok {
		return control.Caller{}, nil, control.ErrForbidden
	}
	var repos []string
	for _, r := range sc.Repos {
		repos = append(repos, r.Address)
	}
	caller := Caller(scope, thread, sc.Autonomy)
	sends := sc.Limits.Sends
	if sends == 0 {
		sends = instance.DefaultSendsPerHour
	}
	caller.OutsideSends = sends / 2
	if caller.OutsideSends == 0 {
		caller.OutsideSends = -1
	}
	return caller, repos, nil
}
