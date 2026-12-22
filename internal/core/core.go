// Package core implements the control API on top of the store and the
// session state machine. Every call goes through one value bound to a
// Caller, and one function checks it.
package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/placement"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Errors returned by the API. They are wrapped with details.
var (
	ErrForbidden = control.ErrForbidden
	ErrDisabled  = errors.New("scope is not enabled")
	ErrBusy      = errors.New("a turn is running")
	ErrNotFound  = errors.New("not found")
	ErrNotOpen   = control.ErrNotOpen // answered, withdrawn, or its agent ended
	// ErrNoTerminal: the thread's agent runs without a terminal, so there
	// is nothing to attach to.
	ErrNoTerminal = errors.New("the agent has no terminal to attach to")
	// ErrClosed: the thread is closed or removed (control.ErrClosed).
	ErrClosed = control.ErrClosed
	// ErrRemovalRefused is control.ErrRemovalRefused.
	ErrRemovalRefused = control.ErrRemovalRefused
)

// Start refusals retain ErrRefused for API callers, with a distinct cause
// so proposal outcomes do not mistake them for a session that takes no input.
var (
	errMachineNotConfigured  = errors.New("machine is not configured")
	errScopeMachineForbidden = errors.New("local is not permitted by scopes[].machines")
	errMachineRefused        = errors.New("explicit machine refused")
	errSupervisorThreadOpen  = errors.New("another supervisor's own thread of the scope is open")
)

// Scope is what the core needs to know about one scope.
type Scope struct {
	ConversationAgent string // configured agent of human conversations

	// Machines restricts ordinary starts; nil permits all, empty permits
	// none. Confined threads remain local independently of this list.
	Machines []string
	Unlisted bool   // stored policy; ordinary starts require a host command-line caller
	Name     string // the config's name for it; wins over its channel's name
	Enabled  bool
	Agent    string // the registered name of the agent of new threads; empty for Core.Agent
	Owner    string // the name of the client that gives the scope its threads
	Model    string // default model
	Effort   string // default effort
	// ShowIn lists the "<client>:<channel>" besides the scope's own where
	// its threads may be linked (design, section 5.2).
	ShowIn []string
	// ConversationsAtOnce is how many of the scope's conversations with its
	// supervisor run a turn at a time (design, section 7.1, "Several at
	// once"). It is 0 in a scope without a supervisor: input waits for no
	// place there, and what waited before is kept.
	ConversationsAtOnce int
	// Fallback is the agent the scope's worker threads move to when their
	// own agent's usage window is used up (#2144, WorkerFallbacks); nil
	// when the scope names none.
	Fallback *ScopeFallback
}

// ScopeFallback is a scope's worker fallback: the agent, by its registered
// name, and the model and effort asked for its sessions; empty takes the
// configured ones for the agent (Core.ModelOf).
type ScopeFallback struct {
	Agent, Model, Effort string
}

// Workspaces makes the working directory of a new thread.
type Workspaces interface {
	// Make makes the working directory of a new thread. Right before the
	// directory appears at its place, Make calls placed with what will
	// identify it there; when placed fails, the directory does not appear.
	Make(ctx context.Context, thread control.ThreadID, repo string, placed func(Placement) error) (dir string, err error)
	// Adopt returns the directory of p when the one at p.Dir is the
	// directory a Make that called placed with p put there, as when a daemon
	// died before it recorded what Make returned. ok is false when nothing
	// is there yet. Any other directory is refused. Adopt changes nothing.
	Adopt(ctx context.Context, thread control.ThreadID, p Placement) (dir string, ok bool, err error)
	// State reads what the workspace at dir holds, and changes nothing.
	State(ctx context.Context, dir string) (control.WorkspaceState, error)
	// Confined returns the directory of a thread started confined, dir, with
	// no repository and outside every workspace: made empty when it is not
	// there, and used as it is when it is, never emptied, moved or written
	// to. An empty dir is the thread's own, as before a scope had one.
	Confined(ctx context.Context, thread control.ThreadID, dir string) (string, error)
}

// Placement identifies a directory a Make put in place: where, and the
// device and inode of the directory it moved there.
type Placement struct {
	Dir   string `json:"dir"`
	Dev   uint64 `json:"dev"`
	Inode uint64 `json:"inode"`
}

// Runner runs agent sessions. The core tells it what to do; what the agent
// then reports comes back through the state machine.
type Runner interface {
	// Start starts the agent of a new session. Once the agent reports that it
	// is ready, the runner sends it s.Input as a Send of s.Principal and s.Key.
	Start(ctx context.Context, s Launch) error
	// Deliver gives input to a session's agent. pending is its row in
	// pending_inputs, which the runner removes once it has handed it over.
	Deliver(ctx context.Context, sessionID, pending int64, in control.Input) error
	// Answer gives the answer of an open request to a session's agent.
	// req is the agent's own id of the request; pending is as for Deliver.
	Answer(ctx context.Context, sessionID, pending int64, req string, a control.Answer) error
	// Interrupt stops a session's running turn. A turn other than 0 names
	// it: nothing is interrupted unless it is the session's running turn,
	// checked in the step that sends the interrupt, and the error then
	// wraps session.ErrRefused. The check is against the turns the runner
	// has recorded, read from the agent every poll: a turn the agent began
	// by itself, or that a person typed at its terminal, before the runner
	// read the named one's end can still get the interrupt of an agent
	// whose interrupt names no turn (#494). by, when it has a Principal, is
	// whose Stop it is: in the same step, the person is recorded on the
	// turn interrupted, unless that turn names someone already, and a stop
	// event is written with by and the turn; the zero Stopper is an
	// interrupt nobody asked for as a stop, which records nothing.
	Interrupt(ctx context.Context, sessionID, turn int64, by session.Stopper) error
	// Resume starts the agent of an asleep session again with its
	// conversation, and sends it f's input as a Send of f.Principal and
	// f.Key once it reports that it is ready, with f.Context before it. A
	// session whose conversation is set aside (sessions.set_aside, AsFresh)
	// is started in a new conversation instead.
	Resume(ctx context.Context, sessionID int64, f FirstInput) error
	// Wake starts the agent of an asleep session again with its
	// conversation and gives it no input, so that the session becomes idle.
	Wake(ctx context.Context, sessionID int64, principal control.Principal) error
	// OnPipes reports whether a session's agent is known to run on pipes,
	// with no terminal a person could attach to.
	OnPipes(sessionID int64) bool
	// AttachSocket returns the socket of the session host whose terminal a
	// person attaches to, once the host listens; it waits for a session
	// that is being started, until ctx ends. A session on pipes is
	// ErrNoTerminal.
	AttachSocket(ctx context.Context, sessionID int64) (string, error)
	// Terminal streams a session's terminal output, as control.API.Terminal
	// says, until ctx ends. A session on pipes is ErrNotFound.
	Terminal(ctx context.Context, sessionID int64, run string, after uint64) (<-chan control.TerminalChunk, error)
	// Device returns the name of the terminal a session's agent runs in,
	// such as /dev/pts/3; "" when it runs on pipes or no process runs.
	Device(ctx context.Context, sessionID int64) string
	// Shut closes a session: it applies session.Close with reason, in step
	// with what the runner reads of the agent, so nothing the agent reports
	// after it is read, and then stops the agent's process, when one runs,
	// and waits for it to end. A refused Close is returned and stops
	// nothing. also runs in the transaction of the change, before it; a
	// session that is closed already is not changed, and runs none of it.
	Shut(ctx context.Context, sessionID int64, reason string, also ...func(*store.Tx) error) error
}

// Remover removes workspaces behind the proof of design section 4.6.
type Remover interface {
	// Remove proves that nothing in the workspace at dir would be lost and
	// then renames it into trash, returning where it went. Any error means
	// the workspace was not removed; a refusal of the proof implements
	// RemovalRefusal.
	Remove(ctx context.Context, dir string) (trash string, err error)
}

// Records compresses the records a removed thread's sessions keep, and
// puts them back as they were for a reopen. Neither call touches a session
// whose records are already in the form asked for, and either finishes what
// an earlier one that a crash stopped began.
type Records interface {
	CompressRecords(ctx context.Context, sessionID int64) error
	ExpandRecords(ctx context.Context, sessionID int64) error
}

// Restorer brings back the directory of a removed or closed thread for a
// reopen (design, section 5.1). Neither of its calls replaces anything: a
// directory at dir, in any form, is refused and left as it is.
type Restorer interface {
	// Restore takes the workspace that a Remover's Remove moved to trash
	// back to dir. An entry no longer there, as after the purge, is an
	// error that wraps fs.ErrNotExist, and nothing changes. Right before
	// the rename, placed, when not nil, is called with what will identify
	// the directory at dir, as Workspaces.Make's is; when it fails, the
	// entry stays in trash.
	Restore(ctx context.Context, trash, dir string, placed func(Placement) error) error
	// Trashed finds the entry in trash of the workspace of thread that was
	// at dir, by its name, for a removal that recorded none; "" when there
	// is none. Several, or a place whose entry's name does not tell whose
	// it was, is an error or "": it never guesses.
	Trashed(thread control.ThreadID, dir string) (string, error)
	// Remake makes the workspace of thread at dir again: a new clone of
	// repo. placed is called as Restore's is.
	Remake(ctx context.Context, thread control.ThreadID, repo, dir string, placed func(Placement) error) error
}

// RemovalRefusal is a Remover's error that says why the proof did not
// hold: the reason, and where in the workspace it was found (repo, and
// what kind of repository that is), with a detail for a person.
type RemovalRefusal interface {
	error
	RemovalRefused() (reason, repo, kind, detail string)
}

// Launch is what Runner.Start needs.
type Launch struct {
	Webhook bool

	AcceptedOperation control.Ops
	Session           int64
	Thread            control.ThreadID
	Agent             string
	Dir               string
	Model             string
	Effort            string
	Principal         control.Principal
	From              string // the "<client>:<id>" the input came from, if relayed
	Key               string
	Input             control.Input
	// Context is what the thread said before, for a session that replaces
	// one whose conversation the agent no longer has; empty otherwise.
	Context string
	// NoInput: the agent is only started, with no first input, as for a
	// session that replaces one woken with none.
	NoInput bool
	// Confined: the thread was started confined (StartConfined). Its
	// directory, Dir, is given by Workspaces.Confined, not cloned; the
	// runner reads the thread's confinement for every launch itself.
	Confined bool

	placed *Placement // a workspace a Make placed before the daemon died
}

// FirstInput is the input a session starts with, as sessions.first_input
// holds it. The core stores it with the state change that starts or wakes
// the session, and sets sessions.launch; the runner clears launch when it
// launches the agent, and keeps the input until a turn reports its id.
type FirstInput struct {
	// PreviousSession must be fully stopped before this new session launches.
	PreviousSession int64 `json:"previous_session,omitempty"`

	Webhook bool `json:"webhook,omitempty"`

	Attachments       []control.IncomingFile `json:"attachments,omitempty"`
	Files             []control.InputFile    `json:"files,omitempty"`
	AcceptedOperation control.Ops            `json:"accepted_operation,omitempty"` // original grant, rechecked from provenance at dispatch

	Principal   control.Principal `json:"principal"`
	From        string            `json:"from,omitempty"`
	Key         string            `json:"key"`
	Text        string            `json:"text"`
	Sent        bool              `json:"sent,omitempty"`         // the turn was started for it, and it was handed to the codec
	TurnID      int64             `json:"turn_id,omitempty"`      // caller turn bound to this initial input
	WrittenAt   int64             `json:"written_at,omitempty"`   // wall time of the original write, for active delivery budgets
	Written     bool              `json:"written,omitempty"`      // it was written to the agent; see agent.Input.Written
	WrittenText *string           `json:"written_text,omitempty"` // text recorded by the codec when written; nil for older inputs
	Current     bool              `json:"current,omitempty"`      // Written was set by a runner that sets this; else it is agent.Input.Earlier
	Wake        bool              `json:"wake,omitempty"`         // the session was asleep: its agent resumes
	NoInput     bool              `json:"no_input,omitempty"`     // woken with no input, as for an attach: the agent is only started
	Dir         string            `json:"dir,omitempty"`          // the workspace, once it is made; a confined thread's from its start
	// Link is the link the input came through, if any (design, section 5.2).
	Link *control.LinkRef `json:"link,omitempty"`
	// Via is the way of the daemon's own the input came through
	// (control.Caller.Via), if any.
	Via string `json:"via,omitempty"`
	// Context goes before Text when the input is handed to the agent; the
	// input event records Text alone. See Launch.Context.
	Context string `json:"context,omitempty"`
	// Before and After are the text the plugins added around Text
	// (control.Input.Before): the agent gets them with it, and the input
	// event keeps them beside it.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// Outside is daemon-only provenance, retained in queued first inputs.
	Outside []control.OutsideText `json:"outside,omitempty"`
	// ConversationKey is empty for the thread's conversation; each fresh
	// wake retains its key even after a failed launch restores set_aside.
	ConversationKey string `json:"conversation_key,omitempty"`
	// Placed is the workspace a Make was about to put in place, until Dir
	// records what it returned.
	Placed *Placement `json:"placed,omitempty"`
}

// pend stores input or an answer for a session's agent until the runner
// has handed it over. req is the agent's id of the request an answer is for;
// earlier is what an input's text is given to the agent after (owed).
func pend(ctx context.Context, tx *store.Tx, sid int64, req string, v any, earlier string) (int64, error) {
	b, _ := json.Marshal(v)
	var turn int64
	if req != "" {
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(id),0) FROM turns WHERE session_id=? AND ended_at IS NULL`, sid).Scan(&turn); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO pending_inputs (session_id, request, data, context,caller_turn) VALUES (?, ?, ?, ?,?)`, sid, req, string(b), earlier, turn)
	if err != nil {
		return 0, fmt.Errorf("core: pending input: %w", err)
	}
	return res.LastInsertId()
}

// owed returns the thread's earlier conversation that session sid's agent was
// not told yet, as its conversation was started with no input
// (sessions.context), for the input about to be stored for it; "" when there
// is none, or when an input not yet reported carries it: the one the agent
// was woken for, or one pending. The runner clears it
// with the report of the input that carried it, so one that never reached the
// agent leaves it to the next. A conversation of one input's own (AsFresh)
// gets none of it.
func owed(ctx context.Context, tx *store.Tx, sid int64) (string, error) {
	var c string
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN set_aside IS NULL AND first_input = '' AND NOT EXISTS
		(SELECT 1 FROM pending_inputs p WHERE p.session_id = s.id AND p.context != '')
		THEN context ELSE '' END FROM sessions s WHERE id = ?`, sid).Scan(&c)
	if err != nil {
		return "", fmt.Errorf("core: earlier conversation: %w", err)
	}
	return c, nil
}

// owedAtWake is owed for a wake's input: what an earlier run of the agent was
// given and never reported carries nothing any more, and a session with no
// conversation to resume is told the thread's earlier conversation by the
// runner.
func owedAtWake(ctx context.Context, tx *store.Tx, sid int64) (string, error) {
	var c string
	if err := tx.QueryRowContext(ctx, `SELECT CASE WHEN agent_session_id = '' THEN '' ELSE context END FROM sessions WHERE id = ?`, sid).Scan(&c); err != nil {
		return "", fmt.Errorf("core: earlier conversation: %w", err)
	}
	return c, nil
}

// AgentDefaults are the model and effort of the threads of one agent, from
// its adapter's section of the config.
type AgentDefaults struct{ Model, Effort string }

// Core is the core of one instance. It has no operations of its own: use
// As to get an API bound to a caller.
type Core struct {
	// SwitchCaller rebuilds a durable request's grant from current daemon
	// configuration. Saved May/Scopes/Limit values are never authorization.
	SwitchCaller func(context.Context, control.Caller, string, string) (control.Caller, error)
	// HandoffFacts tells what is known of the work of a thread whose agent
	// an owner switches, for its handoff, as WorkerFallbacks.Facts does for
	// a fallback move. It is told only of a thread whose workspace is on
	// this machine. Nil tells the workspace's branch only.
	HandoffFacts func(context.Context, FallbackThread) handoff.Facts

	Subscriptions *Subscriptions

	// Attachments resolves authorized service references. Nil reports them as
	// skipped. It is not reachable through the control socket.
	Attachments interface {
		Resolve(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, error)
	}
	Deferred  *DeferredInputs
	Placement *MachinePlacement
	Away      *MachineAway
	// ModelControls composes ordinary model and effort preferences. It is
	// initialized before callers are exposed; nil leaves the capability closed.
	ModelControls *ModelControlService

	// LocalAgents is local's agent allowlist; nil permits configured agents.
	// Confined threads are independent of ordinary machine restrictions.
	LocalAgents []string
	Store       *store.Store
	Machine     *session.Machine
	// ApprovedStart, when set, checks the Start that a person approved as
	// a proposal (control.Caller.Propose) before it is made, as the
	// proposer's connection checked it when it was proposed: the daemon
	// gives the supervisor's repositories (#646). An error refuses it, and
	// the proposal's outcome is failed. Nil checks nothing.
	ApprovedStart func(scope, repo string) error
	Scopes        map[string]Scope              // by scope key
	Owners        map[string]control.ScopeOwner // by client name
	// People resolves a caller's From to a person and says who may act in
	// a scope. Without it no input is allowed.
	People     *people.Directory
	Workspaces Workspaces
	Runner     Runner
	// Agents are the configured agents by registered name, with the defaults
	// of each. Nil: Agent is the only one, with no defaults of its own.
	Agents map[string]AgentDefaults
	// CanOmitProjectSettings is loaded adapter capability metadata. Nil or
	// false refuses research before artifacts; each launch is checked again.
	CanOmitProjectSettings func(agent string) bool
	Agent                  string // the registered name of the agent new sessions use
	Model                  string // default model of a scope without one
	Effort                 string // default effort of a scope without one
	Log                    *slog.Logger
	// SignIn makes dashboard sign-in links; nil when the instance has no
	// dashboard.
	SignIn SignIn
	// Setup is the shared current-owner local dashboard setup operation.
	Setup DashboardSetup
	// HostTerms lists and reads the terminals hataori does not own. Nil
	// when the config leaves them off: HostTerminals and HostScreen are
	// then refused for every caller.
	HostTerms HostTerms
	// Windows has the last report of each window a person started, from
	// the hooks of the plugin they installed; nil when nothing takes the
	// reports. TakeIn is then refused: there is no window to take in.
	Windows Windows
	// HostInput types into tmux panes on the host that hataori does not
	// own. Nil when the config's host_input is off: OperateHost is then
	// refused for every caller, as it is without HostTerms.
	HostInput HostInput
	// HostInputIdle ends an operation of a pane after this long without a
	// key; DefaultHostInputIdle when 0.
	HostInputIdle time.Duration
	// Stopping is closed when the daemon stops: every operation of a pane
	// ends with control.HostStopping, and OperateHost is refused. Nil
	// never closes.
	Stopping <-chan struct{}
	// Remover removes the workspaces of closed threads. It is the only way
	// the core removes a workspace; nil refuses every Remove.
	Remover Remover
	// Restorer takes a removed thread's workspace back from trash, or makes
	// it again, for a reopen; nil refuses a reopen that needs either.
	Restorer Restorer
	// Records compresses a removed thread's session records and expands
	// them for a reopen; nil leaves them as they are.
	Records Records
	// Hooks runs the plugins' handlers on the input hook points (design,
	// section 7.3) inside Start and Send, before the input is accepted.
	// Nil: there are none, and input is not held up.
	Hooks control.Hooks
	// PluginDashboard is structured owner-view data on existing plugin peers.
	// It supplies current effective grants; core.check owns authorization.
	PluginDashboard control.PluginDashboard
	// Preface, when set, is what the agent of an asleep thread is given
	// before the input of a Send that wakes it (FirstInput.Context), read
	// in the Send's transaction, unless the Send is a fresh caller's
	// (AsFresh). The daemon's supervisor client names there the wakes a
	// supervisor's thread answered in conversations of their own since its
	// conversation's last turn (design, section 7.1, #676). Nil gives
	// nothing.
	Preface func(ctx context.Context, tx *store.Tx, thread control.ThreadID) (string, error)
	// TurnContext supplies daemon context before an input, in the same
	// transaction as its durable handoff; it never enters the input event.
	TurnContext func(ctx context.Context, tx *store.Tx, session int64) (string, error)
	// SelectFresh selects an adapter for a daemon-only, confined fresh Send.
	// It runs in the accepted input transaction; nil keeps the current adapter.
	SelectFresh func(context.Context, *store.Tx, control.ThreadID, int64, string) (*FreshSelection, error)
	// SupervisorOf, when set, returns the supervisor thread that started a
	// thread of scope whose thread_created event, at pos, names from; 0
	// when no supervisor did (FailedStart.Supervisor). Nil gives none.
	SupervisorOf func(ctx context.Context, db *sql.DB, scope, from string, pos uint64) (control.ThreadID, error)

	// stateRead, set by tests, is called between the two reads of a thread's
	// state in a Send: sendHooks's and its transaction's. It also runs
	// when sendHooks skips an already accepted key, before the transaction.
	stateRead func()

	channelNames        channelNameSources
	workerEffortSources workerEffortSources

	locks   keyedMutex
	places  places
	hostOps hostOpSet
	layouts layouts
	held    heldInputs
}

// keyedMutex serializes work per key.
type keyedMutex struct {
	mu   sync.Mutex
	held map[string]*keyLock
}

type keyLock struct {
	sync.Mutex
	users int
}

// lock locks key and returns the function that unlocks it.
func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	if k.held == nil {
		k.held = map[string]*keyLock{}
	}
	l := k.held[key]
	if l == nil {
		l = &keyLock{}
		k.held[key] = l
	}
	l.users++
	k.mu.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		k.mu.Lock()
		if l.users--; l.users == 0 {
			delete(k.held, key)
		}
		k.mu.Unlock()
	}
}

// HostTerms lists and reads the terminals on the host, leaving out those
// a process under one of owned uses. It changes nothing. Screen's ok is
// false for a pane that List would not return.
type HostTerms interface {
	List(ctx context.Context, owned []int) ([]control.HostTerminal, error)
	Screen(ctx context.Context, pane string, owned []int) (screen string, ok bool, err error)
	// View is Screen with the cursor's position.
	View(ctx context.Context, pane string, owned []int) (v control.HostView, ok bool, err error)
}

// SignIn makes single-use dashboard sign-in links. The session a link
// opens belongs to person, on the listener way names (empty: the loopback
// listener when there is one, else the web listener).
type SignIn interface {
	NewLink(ctx context.Context, person string, way control.Way) (string, error)
}

// MaySignIn reports access to the default owner link/session path. Explicit
// scoped member approval is revalidated separately and never widens this
// owner predicate (design, section 10).
func (c *Core) MaySignIn(person string) bool {
	return person != "" && person == c.People.Owner()
}

// ErrNoDashboard is returned by SignInLink when the instance has no
// dashboard (control.ErrNoDashboard).
var ErrNoDashboard = control.ErrNoDashboard

// As returns the API as seen by caller. It is the only way to reach an
// operation. A caller's From is resolved to its person here.
func (c *Core) As(caller control.Caller) control.API {
	if caller.From != "" {
		name, _ := c.People.Resolve(caller.From) // "" for a guest
		caller.Principal = control.Principal(name)
	}
	return &api{c: c, caller: caller}
}

// AsFresh is As, except that a Send of it is taken only by an asleep
// thread, whose agent it starts in a new conversation, for that input
// alone: the conversation the session had is set aside
// (sessions.set_aside), and is the session's again once it is asleep,
// failed or closed, so the next Send resumes it. The runner puts the
// session to sleep when that conversation's turn ends, unless a question
// of its turn is open: such an idle conversation takes the next Send of
// this kind as ordinary input, in a new turn (#2031). Any other thread that
// is not asleep is ErrAwake, and the Send takes nothing. It is no operation
// of the control API: the supervisor's waker gives each own-thread wake to a
// conversation of its own (design, section 7.1, #676).
func (c *Core) AsFresh(caller control.Caller) control.API {
	a := c.As(caller).(*api)
	a.fresh = true
	return a
}

// ErrAwake is a fresh caller's Send to a thread that is not asleep
// (AsFresh), nor idle in a conversation of its own that a question kept
// awake: nothing was taken.
var ErrAwake = errors.New("the thread is not asleep")

type api struct {
	switchReplay int64 // daemon-only row of an input held behind a switch

	deferredID   int64 // daemon-only dispatch; never restored from caller provenance
	heldReplay   bool
	heldActionID int64
	c            *Core
	caller       control.Caller
	fresh        bool // AsFresh
	// approver is the person whose approval of a proposal this call carries
	// out, when the call is that. A start that names no machine runs only
	// where the approver's own start could (#2028).
	approver *control.Caller
}

// check is the one authorization function: the caller must be allowed op,
// and the operation name when the caller is limited (granted), and scope,
// when it is not empty, must be one of the caller's. A refusal writes one
// log line.
func (a *api) check(op control.Ops, name, scope string, view ...pluginViewKey) error {
	if err := a.granted(name, scope); err != nil {
		return err
	}
	if name == "PluginViews" || name == "PluginView" {
		if a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() || a.caller.NoText {
			return a.refused(name, scope, "plugin views require the current owner")
		}
		if name == "PluginView" && (len(view) != 1 || a.c.PluginDashboard == nil || !a.c.PluginDashboard.Granted(view[0].plugin, view[0].view)) {
			return a.refused(name, scope, "the exact plugin dashboard view is not granted")
		}
	}
	if a.caller.May.Has(op) && (scope == "" || slices.Contains(a.caller.Scopes, scope)) {
		if op == control.OpRead && scope != "" && !a.personSees(scope) {
			return a.refused(name, scope, "the person may not act in the scope")
		}
		return nil
	}
	a.c.Log.Warn("control call refused", a.via("op", name, "principal", string(a.caller.Principal), "scope", scope)...)
	return fmt.Errorf("core: %s in scope %q: %w", name, scope, ErrForbidden)
}

// via adds the caller's Via, when it has one, to the attributes of a log
// line about one of its calls.
func (a *api) via(attrs ...any) []any {
	if a.caller.Via != "" {
		attrs = append(attrs, "via", a.caller.Via)
	}
	return attrs
}

// protocolNames are the names in docs/protocol.md of the operations whose
// method has another name.
var protocolNames = map[string]string{"CloseThread": "Close", "RemoveThread": "Remove", "ReopenThread": "Reopen"}

// granted refuses an operation that the caller's Limit does not name, by
// its name in the protocol, with one log line naming the operation, the
// scope and the caller. A caller without a Limit is granted every
// operation; check then decides as before.
func (a *api) granted(name, scope string) error {
	l := a.caller.Limit
	if l == nil {
		return nil
	}
	if p, ok := protocolNames[name]; ok {
		name = p
	}
	if slices.Contains(l.Operations, name) {
		return nil
	}
	attrs := []any{"op", name, "scope", scope, "principal", string(a.caller.Principal), "reason", "the operation is not granted"}
	if a.caller.From != "" {
		attrs = append(attrs, "from", a.caller.From)
	}
	a.c.Log.Warn("control call refused", a.via(attrs...)...)
	// The answer names the scope only when it is one of the caller's: a
	// thread's or a request's scope the caller may not see is in the log
	// line alone (#479).
	if scope == "" || !slices.Contains(a.caller.Scopes, scope) {
		return fmt.Errorf("core: %s: not granted: %w", name, ErrForbidden)
	}
	return fmt.Errorf("core: %s in scope %q: not granted: %w", name, scope, ErrForbidden)
}

// act checks a call that gives the agent input, or stops it: check, and
// the caller's person must be allowed in scope. It is the one place that
// decides whose input reaches the agent (design, section 5.1).
func (a *api) act(ctx context.Context, op control.Ops, name, scope string) error {
	if err := a.check(op, name, scope); err != nil {
		return err
	}
	if a.c.People.May(string(a.caller.Principal), scope) {
		return nil
	}
	return a.refused(name, scope, "the person may not act in the scope")
}

// sees reports whether the caller may read scope: it is one of the
// caller's scopes, and personSees.
func (a *api) sees(scope string) bool {
	return slices.Contains(a.caller.Scopes, scope) && a.personSees(scope)
}

// personSees reports whether the caller may read scope as far as its
// person goes: always, unless the caller has ReadAsPerson, whose reads
// need the person to be allowed in the scope as its input does.
func (a *api) personSees(scope string) bool {
	return !a.caller.ReadAsPerson || a.c.People.May(string(a.caller.Principal), scope)
}

// refused logs one line for a call refused because of the caller's person,
// with the client and the id it came from, and returns ErrForbidden. A
// caller without a person is a guest, whatever reason says.
func (a *api) refused(name, scope, reason string) error {
	if a.caller.Principal == "" {
		reason = "a guest"
	}
	attrs := []any{"op", name, "scope", scope, "reason", reason}
	if client, id, ok := people.Split(a.caller.From); ok {
		attrs = append(attrs, "client", client, "id", id)
	}
	if a.caller.Principal != "" {
		attrs = append(attrs, "person", string(a.caller.Principal))
	}
	a.c.Log.Warn("control call refused", a.via(attrs...)...)
	if scope == "" {
		return fmt.Errorf("core: %s: %w", name, ErrForbidden)
	}
	return fmt.Errorf("core: %s in scope %q: %w", name, scope, ErrForbidden)
}

// ordinaryOnly refuses a call on thread id of scope, for a caller with
// OrdinaryOnly, when the thread is a confined one. A thread's kind never
// changes, so it is not read in the call's own transaction.
func (a *api) ordinaryOnly(ctx context.Context, name, scope string, id control.ThreadID) error {
	if !a.caller.OrdinaryOnly {
		return nil
	}
	kind, err := a.c.Kind(ctx, id)
	if err != nil {
		return err
	}
	if !kind.Confined() {
		return nil
	}
	return fmt.Errorf("%w: thread %d is a %s thread, which takes input from people only",
		a.refused(name, scope, fmt.Sprintf("thread %d is a %s thread", id, kind)), id, kind)
}

// marked returns in with the caller's mark, if it has one, as its first
// line.
func (a *api) marked(in control.Input) control.Input {
	if a.caller.Mark != "" {
		in.Text = a.caller.Mark + "\n" + in.Text
	}
	return in
}

// Input is the first input as Start or Send gave it: its text, link, the
// text the plugins added, and the caller's Via.
func (f FirstInput) Input() control.Input {
	return control.Input{Text: f.Text, Link: f.Link, Before: f.Before, After: f.After, Via: f.Via, Attachments: f.Attachments, Files: f.Files, Outside: f.Outside}
}

// The input hook points, in the order they run (design, section 7.3).
const (
	PointBeforeAgentRun    = "before_agent_run"
	PointBeforePromptBuild = "before_prompt_build"
)

// inputHooks runs the input hook points for in, an input of op (Start or
// Send) to thread, 0 for a Start, in scope, before the core accepts it:
// before_agent_run, which may stop it, then before_prompt_build, whose
// added text it returns in in.Before and in.After, never the caller's. A
// stopped input is refused with a *control.Stopped and one log line, and
// nothing of it is kept. Without Hooks it calls nothing.
func (a *api) inputHooks(ctx context.Context, op string, thread control.ThreadID, scope string, in control.Input) (control.Input, error) {
	return a.runInputHooks(ctx, op, thread, scope, in, PointBeforeAgentRun, PointBeforePromptBuild)
}

// runInputHooks is inputHooks at points.
func (a *api) runInputHooks(ctx context.Context, op string, thread control.ThreadID, scope string, in control.Input, points ...string) (control.Input, error) {
	in.Before, in.After = "", ""
	if a.c.Hooks == nil {
		return in, nil
	}
	for _, point := range points {
		r := a.c.Hooks.Run(ctx, control.HookCall{Point: point, Thread: thread, Scope: scope, Text: in.Text})
		if err := ctx.Err(); err != nil {
			return in, err // the caller gave up: no plugin stopped it
		}
		if r.Stopped {
			attrs := []any{"op", op, "scope", scope, "point", point, "plugin", r.By, "failed", r.Failed,
				"principal", string(a.caller.Principal)}
			if thread != 0 {
				attrs = append(attrs, "thread", int64(thread))
			}
			if a.caller.From != "" {
				attrs = append(attrs, "from", a.caller.From)
			}
			a.c.Log.Warn("input stopped by a plugin", attrs...) // without the text, and the reason, which may quote it
			return in, fmt.Errorf("core: %s in %q: %w", op, scope, &control.Stopped{Point: point, Plugin: r.By, Reason: r.Reason, Failed: r.Failed})
		}
		if point == PointBeforePromptBuild {
			in.Before, in.After = r.Before, r.After
		}
	}
	return in, nil
}

// noThread is a thread number no thread has.
const noThread control.ThreadID = -1

// filterScope checks a read with filter f and returns the one scope f
// names, or "" for all of the caller's. A thread or link that does not
// exist names no scope: the read finds nothing. A thread, or a link's
// thread, of a scope the caller may not see is read as a thread that does
// not exist: f is changed to name noThread, so that the answer, the
// caught_up mark's position too, tells the caller neither that the thread
// exists nor its scope. The log line names both scopes. A filter whose
// thread is in another of the caller's scopes than the one it names
// matches nothing, and is refused.
func (a *api) filterScope(ctx context.Context, name string, f *control.Filter) (string, error) {
	if err := a.granted(name, f.Scope); err != nil {
		return "", err
	}
	scope := f.Scope
	if f.Thread != 0 {
		ts, err := a.c.scopeOf(ctx, a.c.Store.DB, f.Thread)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", err
		}
		if ts != "" && !a.sees(ts) {
			a.unseen(name, *f, f.Thread, ts)
			f.Thread, ts = noThread, ""
		}
		if f.Scope != "" && ts != "" && f.Scope != ts {
			a.c.Log.Warn("control call refused", "op", name, "principal", string(a.caller.Principal), "scope", f.Scope, "thread_scope", ts)
			return "", fmt.Errorf("core: %s: filter names scopes %q and %q: %w", name, f.Scope, ts, ErrForbidden)
		}
		if scope == "" {
			scope = ts
		}
	}
	if l := f.Link; l != nil && f.Thread != noThread {
		var id control.ThreadID
		var ts string
		err := a.c.Store.DB.QueryRowContext(ctx, `SELECT t.id, t.scope FROM links l JOIN threads t ON t.id = l.thread_id
			WHERE l.client = ? AND l.channel = ? AND l.thread = ?`, l.Client, l.Channel, l.Thread).Scan(&id, &ts)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("core: %s: link: %w", name, err)
		}
		if err == nil && !a.sees(ts) {
			a.unseen(name, *f, id, ts)
			f.Thread = noThread
		}
	}
	return scope, a.check(control.OpRead, name, scope)
}

// unseen logs a read whose filter f names thread id of scope ts, which the
// caller may not see: with the filter's scope, the thread's, and who asked.
func (a *api) unseen(name string, f control.Filter, id control.ThreadID, ts string) {
	attrs := []any{"op", name, "principal", string(a.caller.Principal), "scope", f.Scope, "thread", int64(id), "thread_scope", ts}
	if client, cid, ok := people.Split(a.caller.From); ok {
		attrs = append(attrs, "client", client, "id", cid)
	}
	a.c.Log.Warn("control read names a thread the caller may not see", attrs...)
}

// scopeOf returns the scope of thread id; ErrNotFound when there is no
// such thread.
func (c *Core) scopeOf(ctx context.Context, q querier, id control.ThreadID) (string, error) {
	var scope string
	err := q.QueryRowContext(ctx, `SELECT scope FROM threads WHERE id = ?`, int64(id)).Scan(&scope)
	if errors.Is(err, sql.ErrNoRows) {
		return "", noThreadErr(id)
	}
	if err != nil {
		return "", fmt.Errorf("core: thread %d: %w", id, readFailed(err))
	}
	return scope, nil
}

// checkThread checks a call on thread id with check, in the thread's scope,
// and returns that scope.
func (a *api) checkThread(ctx context.Context, op control.Ops, name string, id control.ThreadID) (string, error) {
	scope, err := a.threadScope(ctx, name, id)
	if err != nil {
		return "", err
	}
	if err := a.check(op, name, scope); err != nil {
		return "", err
	}
	if op&control.OpRead != 0 {
		hidden, err := a.privateFromSession(ctx, id)
		if err != nil {
			return "", err
		}
		if hidden {
			return "", a.refused(name, scope, "another session's private conversation")
		}
	}
	return scope, nil
}

// threadScope is the scope of thread id for operation name. A caller not
// granted the operation is refused first, whether the thread exists or
// not, so that it learns nothing of the thread; the refusal is logged
// with the thread's scope when there is one. A thread of a scope that is
// not one of the caller's is answered as a thread that does not exist,
// ErrNotFound with the same message, so that the caller learns neither
// that it exists nor its scope (#479); the log line names the scope.
func (a *api) threadScope(ctx context.Context, name string, id control.ThreadID) (string, error) {
	scope, err := a.c.scopeOf(ctx, a.c.Store.DB, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}
	if gerr := a.granted(name, scope); gerr != nil {
		return "", gerr
	}
	if err == nil && !slices.Contains(a.caller.Scopes, scope) {
		a.hidden(name, "thread", strconv.FormatInt(int64(id), 10), scope)
		return "", noThreadErr(id)
	}
	return scope, err
}

// noThreadErr is the error for thread id when there is no such thread, as
// scopeOf returns it.
func noThreadErr(id control.ThreadID) error {
	return fmt.Errorf("core: thread %d: %w", id, ErrNotFound)
}

// hidden logs a call that names something (a thread, a request, a link) of
// scope, which is not one of the caller's: the call is answered as if it
// did not exist.
func (a *api) hidden(name, what, which, scope string) {
	attrs := []any{"op", name, "principal", string(a.caller.Principal), what, which, "thread_scope", scope,
		"reason", "a scope the caller may not see"}
	if client, cid, ok := people.Split(a.caller.From); ok {
		attrs = append(attrs, "client", client, "id", cid)
	}
	a.c.Log.Warn("control call refused", a.via(attrs...)...)
}

// left refuses a call that may start an agent or a turn in scope when the
// scope is no longer in the config: what is there is read, stopped, closed
// and removed only.
func (a *api) left(name, scope string) error {
	if _, ok := a.c.Scopes[scope]; ok {
		return nil
	}
	a.c.Log.Warn("control call refused", a.via("op", name, "principal", string(a.caller.Principal), "scope", scope, "reason", "the scope is not in the config")...)
	return fmt.Errorf("core: %s in scope %q, which is not in the config: %w", name, scope, ErrDisabled)
}

// LeftScopes are the scopes that have a thread and are not in the config.
func (c *Core) LeftScopes(ctx context.Context) ([]string, error) {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT DISTINCT scope FROM threads ORDER BY scope`)
	if err != nil {
		return nil, fmt.Errorf("core: scopes of threads: %w", err)
	}
	defer rows.Close()
	var left []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("core: scopes of threads: %w", err)
		}
		if _, ok := c.Scopes[s]; !ok {
			left = append(left, s)
		}
	}
	return left, rows.Err()
}

// actThread is checkThread for a call that gives the agent input, or stops
// it: act in the thread's scope.
func (a *api) actThread(ctx context.Context, op control.Ops, name string, id control.ThreadID) (string, error) {
	scope, err := a.actThreadGrant(ctx, op, name, id)
	if err != nil {
		return scope, err
	}
	return scope, a.subscriptionThread(ctx, name, scope, id)
}

// actThreadGrant permits retaining raw work, not executing it. Only callers
// with a durable hold path may defer the separate subscription execution check.
func (a *api) actThreadGrant(ctx context.Context, op control.Ops, name string, id control.ThreadID) (string, error) {
	scope, err := a.threadScope(ctx, name, id)
	if err != nil {
		return "", err
	}
	return scope, a.act(ctx, op, name, scope)
}

func (a *api) Threads(ctx context.Context, f control.Filter) ([]control.ThreadInfo, error) {
	scope, err := a.filterScope(ctx, "Threads", &f)
	if err != nil {
		return nil, err
	}
	var scopes []string
	for _, s := range a.caller.Scopes {
		if a.personSees(s) {
			scopes = append(scopes, s)
		}
	}
	if scope != "" {
		scopes = []string{scope}
	}
	if len(scopes) == 0 {
		return nil, nil
	}
	q := threadSelect + ` WHERE scope IN (?` + strings.Repeat(",?", len(scopes)-1) + `)`
	var args []any
	for _, s := range scopes {
		args = append(args, s)
	}
	if f.Thread != 0 {
		q += ` AND id = ?`
		args = append(args, int64(f.Thread))
	}
	if l := f.Link; l != nil {
		q += ` AND id IN (SELECT thread_id FROM links WHERE client = ? AND channel = ? AND thread = ?)`
		args = append(args, l.Client, l.Channel, l.Thread)
	}
	rows, err := a.c.Store.DB.QueryContext(ctx, q+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("core: threads: %w", err)
	}
	defer rows.Close()
	var out []control.ThreadInfo
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // the store has one connection: summary needs it
	sids := make([]int64, len(out))
	for i := range out {
		hidden, err := a.privateFromSession(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		if hidden {
			out[i] = control.ThreadInfo{ID: out[i].ID, Kind: out[i].Kind, State: out[i].State, Restricted: true, Links: []control.ThreadLink{}}
			continue
		}
		if err := a.c.starter(ctx, &out[i]); err != nil {
			return nil, err
		}
		if sids[i], err = a.summary(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	a.c.terminals(ctx, out, sids)
	return out, nil
}

// terminals fills the terminal of each thread in ts that may have a process,
// asking the runner about the session in sids at the same index. The
// sessions' hosts are asked at once, within one bound, so that hosts that
// do not answer delay a list by that bound at most.
func (c *Core) terminals(ctx context.Context, ts []control.ThreadInfo, sids []int64) {
	ctx, cancel := context.WithTimeout(ctx, terminalsTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i := range ts {
		if sids[i] == 0 || !hasProcess(ts[i].State) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ts[i].Terminal = c.Runner.Device(ctx, sids[i])
		}()
	}
	wg.Wait()
}

// terminalsTimeout bounds how long terminals waits for the sessions' hosts.
const terminalsTimeout = time.Second

// summary fills the fields of t that come from its sessions, turns and
// events: the current session's agent, model and effort, the number of
// turns, the background of the last turn_ended event, and the last line of
// output unless the caller may not read text. It returns the current
// session, 0 for none; terminals fills the terminal.
func (a *api) summary(ctx context.Context, t *control.ThreadInfo) (int64, error) {
	if err := a.markSummary(ctx, t); err != nil {
		return 0, err
	}
	db := a.c.Store.DB
	var sid int64
	err := db.QueryRowContext(ctx, `SELECT s.id, s.agent, s.model, s.effort,s.io_error,
		(SELECT count(*) FROM turns u JOIN sessions v ON v.id = u.session_id WHERE v.thread_id = s.thread_id)
		FROM sessions s WHERE s.thread_id = ? ORDER BY s.id DESC LIMIT 1`, int64(t.ID)).Scan(&sid, &t.Agent, &t.Model, &t.Effort, &t.IOPaused, &t.Turns)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("core: thread summary: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		sid = 0
	}
	if err := db.QueryRowContext(ctx, `SELECT coalesce(machine,'') FROM threads WHERE id=?`, int64(t.ID)).Scan(&t.Machine); err != nil {
		return 0, err
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*)>0,coalesce(max(reason),'') FROM pending_placements WHERE thread_id=?`, int64(t.ID)).Scan(&t.PlacementPending, &t.PlacementReason); err != nil {
		return 0, err
	}
	if t.IOPaused == ErrPlacementWait.Error() {
		t.PlacementPending = true
		t.PlacementReason = t.IOPaused
	}
	if t.Machine != "" && a.c.Placement != nil && a.c.Placement.Status != nil {
		status := a.c.Placement.Status(t.Machine)
		t.Availability = &status
	}
	if a.c.Away != nil && t.Machine != "" && t.Machine != store.LocalMachine {
		status, err := a.c.Away.Status(ctx, t.Machine)
		if err != nil {
			return 0, err
		}
		if status.State != "ready" {
			status.LastKnownState = t.State
			var at int64
			if err := db.QueryRowContext(ctx, `SELECT updated_at FROM sessions WHERE id=?`, sid).Scan(&at); err != nil {
				return 0, err
			}
			knownAt := time.UnixMilli(at)
			status.LastKnownAt = &knownAt
		}
		t.Availability = &status
	}
	var (
		turn, used, size sql.NullInt64
		today            int64
		day              string
	)
	err = db.QueryRowContext(ctx, `SELECT tokens_turn, tokens_today, tokens_day, context_used, context_size FROM threads WHERE id = ?`,
		int64(t.ID)).Scan(&turn, &today, &day, &used, &size)
	if err != nil {
		return 0, fmt.Errorf("core: thread summary: %w", err)
	}
	if turn.Valid {
		t.Tokens = &control.TokenCount{Turn: turn.Int64}
		if now := a.c.now(); day == session.DayOf(now, a.c.Machine.Zone) {
			t.Tokens.Today = today
		}
	}
	if used.Valid && size.Valid {
		t.Context = &control.Context{Used: used.Int64, Size: size.Int64}
	}
	var last control.TurnCost
	err = db.QueryRowContext(ctx, `SELECT u.tools, u.tokens_input, u.tokens_cache_read, u.tokens_cache_write, u.tokens_output
		FROM turns u JOIN sessions v ON v.id = u.session_id WHERE v.thread_id = ? ORDER BY u.id DESC LIMIT 1`,
		int64(t.ID)).Scan(&last.Tools, &last.Input, &last.CacheRead, &last.CacheWrite, &last.Output)
	switch {
	case err == nil:
		t.LastTurn = &last
	case !errors.Is(err, sql.ErrNoRows):
		return 0, fmt.Errorf("core: thread summary: %w", err)
	}
	var data []byte
	err = db.QueryRowContext(ctx, `SELECT data FROM events WHERE thread_id = ? AND kind = 'turn_ended'
		ORDER BY pos DESC LIMIT 1`, int64(t.ID)).Scan(&data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("core: thread summary: %w", err)
	}
	if err == nil {
		var e struct {
			Background int `json:"background"`
		}
		json.Unmarshal(data, &e)
		t.Background = e.Background
	}
	if t.Links, err = a.c.links(ctx, t.ID); err != nil {
		return 0, err
	}
	if a.caller.NoText {
		t.Title = "" // a person wrote it
	} else {
		var producer lastProducer
		if t.Last, producer, err = a.c.lastLine(ctx, t.ID); err != nil {
			return 0, err
		}
		if t.Last != "" {
			if t.LastTextOutside, err = a.c.lastTextMarks(ctx, t.ID, producer); err != nil {
				return 0, err
			}
		}
		if t.Name, err = a.c.linkName(ctx, t.Links); err != nil {
			return 0, err
		}
	}
	return sid, nil
}

// links returns the thread's links, the first one first; never nil.
func (c *Core) links(ctx context.Context, id control.ThreadID) ([]control.ThreadLink, error) {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT client, channel, thread, opened FROM links WHERE thread_id = ? ORDER BY id`, int64(id))
	if err != nil {
		return nil, fmt.Errorf("core: links of thread %d: %w", id, err)
	}
	defer rows.Close()
	out := []control.ThreadLink{}
	for rows.Next() {
		var l control.ThreadLink
		if err := rows.Scan(&l.Client, &l.Channel, &l.Thread, &l.Opened); err != nil {
			return nil, fmt.Errorf("core: links of thread %d: %w", id, err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// hasProcess reports whether a thread in state s may have an agent
// process running: not asleep, closed, removed or failed.
func hasProcess(s control.State) bool {
	switch s {
	case control.Creating, control.Idle, control.Running, control.Waiting:
		return true
	}
	return false
}

// now is the machine's clock.
func (c *Core) now() time.Time {
	if c.Machine.Now != nil {
		return c.Machine.Now()
	}
	return time.Now()
}

// lastLine returns the last line of the thread's text output that is not
// blank, trimmed and cut to control.LastMax bytes at a character boundary.
// Each text event is a whole message of the agent, so a line never spans
// two events.
func (c *Core) lastLine(ctx context.Context, id control.ThreadID) (string, lastProducer, error) {
	rows, err := c.Store.DB.QueryContext(ctx,
		`SELECT time, data FROM events WHERE thread_id = ? AND kind = 'text' ORDER BY pos DESC`, int64(id))
	if err != nil {
		return "", lastProducer{}, fmt.Errorf("core: last line: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			at   int64
			data []byte
		)
		if err := rows.Scan(&at, &data); err != nil {
			return "", lastProducer{}, fmt.Errorf("core: last line: %w", err)
		}
		var e struct {
			Text    string `json:"text"`
			Session int64  `json:"session"`
		}
		json.Unmarshal(data, &e)
		lines := strings.Split(e.Text, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(lines[i]); l != "" {
				return cut(l, control.LastMax), lastProducer{Session: e.Session, At: at}, nil
			}
		}
	}
	return "", lastProducer{}, rows.Err()
}

// cut cuts s to at most n bytes at a character boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

const threadSelect = `SELECT id, scope, title, repo, started_by, state, created_at, updated_at, confined, kind FROM threads`

func scanThread(row interface{ Scan(...any) error }) (control.ThreadInfo, error) {
	var (
		t          control.ThreadInfo
		by, state  string
		created, u int64
	)
	if err := row.Scan(&t.ID, &t.Scope, &t.Title, &t.Repo, &by, &state, &created, &u, &t.Confined, &t.Kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return t, fmt.Errorf("core: thread: %w", ErrNotFound)
		}
		return t, fmt.Errorf("core: thread: %w", err)
	}
	t.StartedBy, t.State = control.Principal(by), control.State(state)
	t.Created, t.Updated = time.UnixMilli(created), time.UnixMilli(u)
	return t, nil
}

// starter names who started t as the person, in place of what its row
// records. A name of today's people is kept. Otherwise the id the start
// came from, which its thread_created event records since the daemon kept
// it (#222), names the person who lists it; else the recorded value does
// (people.Directory.Recorded); else it stays as it is.
func (c *Core) starter(ctx context.Context, t *control.ThreadInfo) error {
	by := string(t.StartedBy)
	if by == "" || c.People.Listed(by) {
		return nil
	}
	var data []byte
	err := c.Store.DB.QueryRowContext(ctx, `SELECT data FROM events WHERE thread_id = ? AND kind = 'thread_created' ORDER BY pos LIMIT 1`, int64(t.ID)).Scan(&data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("core: thread %d: its start: %w", t.ID, err)
	}
	var created struct {
		From string `json:"from"`
	}
	if len(data) > 0 && json.Unmarshal(data, &created) == nil && created.From != "" {
		if name, ok := c.People.Resolve(created.From); ok {
			t.StartedBy = control.Principal(name)
			return nil
		}
	}
	if name, ok := c.People.Recorded(by, c.Scopes[t.Scope].Owner); ok {
		t.StartedBy = control.Principal(name)
	}
	return nil
}

func (a *api) Thread(ctx context.Context, id control.ThreadID, recent, events int) (control.ThreadDetail, error) {
	if _, err := a.checkThread(ctx, control.OpRead, "Thread", id); err != nil {
		return control.ThreadDetail{}, err
	}
	t, err := scanThread(a.c.Store.DB.QueryRowContext(ctx, threadSelect+` WHERE id = ?`, int64(id)))
	if err != nil {
		return control.ThreadDetail{}, err
	}
	if err := a.c.starter(ctx, &t); err != nil {
		return control.ThreadDetail{}, err
	}
	sid, err := a.summary(ctx, &t)
	if err != nil {
		return control.ThreadDetail{}, err
	}
	ts := []control.ThreadInfo{t}
	a.c.terminals(ctx, ts, []int64{sid})
	d := control.ThreadDetail{ThreadInfo: ts[0]}
	// A non-blocking question stays open while its turn runs on or after the
	// turn ended (#1111), so it is listed in those states too.
	if questionOpen(t.State) {
		if r, ok, err := a.c.openRequest(ctx, a.c.Store.DB, id); err != nil {
			return d, err
		} else if ok {
			if a.caller.NoText {
				r.Text, r.Choices = "", nil
			}
			d.Requests = append(d.Requests, r)
		}
	}
	rows, err := a.c.Store.DB.QueryContext(ctx, `SELECT handle, target, reason FROM approvals WHERE asks_in = ? AND state = 'open' ORDER BY id`, id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var r control.Request
		var target int64
		var reason string
		if err := rows.Scan(&r.ID, &target, &reason); err != nil {
			rows.Close()
			return d, err
		}
		r.Kind = control.Approval
		if !a.caller.NoText {
			r.Text = fmt.Sprintf("Interrupt thread %d? %s", target, reason)
		}
		r.Choices = []control.Choice{{Label: "Approve", Token: "approve"}, {Label: "Refuse", Token: "refuse"}}
		d.Requests = append(d.Requests, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return d, err
	}
	rows.Close()
	if d.Requests, err = a.c.openProposals(ctx, id, d.Requests, a.caller.NoText); err != nil {
		return d, err
	}
	if !a.caller.NoText {
		if d.Recent, err = a.c.recentText(ctx, id, recent); err != nil {
			return d, err
		}
	}
	if d.Cancelled, err = a.cancelled(ctx, id); err != nil {
		return d, err
	}
	if d.Refused, err = a.refusedPosts(ctx, id); err != nil {
		return d, err
	}
	if d.FailedStart, err = a.failedStart(ctx, t); err != nil {
		return d, err
	}
	d.Events, err = a.c.Store.Last(ctx, id, min(events, control.MaxEvents), a.mayRead)
	for i := range d.Events {
		d.Events[i] = a.readable(d.Events[i])
	}
	return d, err
}

// cancelled is thread id's last posts that a plugin cancelled, from the
// post_cancelled events the chat front end wrote (#352), newest last; a
// plugin's reason, which is text, is left out for a caller that may not
// read text.
func (a *api) cancelled(ctx context.Context, id control.ThreadID) ([]control.CancelledPost, error) {
	var out []control.CancelledPost
	err := a.posts(ctx, id, "post_cancelled", control.CancelledMax, func(at time.Time, data []byte) {
		var c control.CancelledPost
		if json.Unmarshal(data, &c) != nil {
			return
		}
		c.Time = at
		if a.caller.NoText {
			c.Reason = "" // as the event's text field is left out
		}
		out = append(out, c)
	})
	return out, err
}

// refusedPosts is thread id's last posts that the chat service refused, from
// the post_refused events (#569), as cancelled is.
func (a *api) refusedPosts(ctx context.Context, id control.ThreadID) ([]control.RefusedPost, error) {
	var out []control.RefusedPost
	err := a.posts(ctx, id, "post_refused", control.RefusedMax, func(at time.Time, data []byte) {
		var p control.RefusedPost
		if json.Unmarshal(data, &p) != nil {
			return
		}
		p.Time = at
		if a.caller.NoText {
			p.Reason = "" // as the event's text field is left out
		}
		out = append(out, p)
	})
	return out, err
}

// posts gives fn the time and the data of thread id's last n events of
// kind, oldest first.
func (a *api) posts(ctx context.Context, id control.ThreadID, kind string, n int, fn func(at time.Time, data []byte)) error {
	rows, err := a.c.Store.DB.QueryContext(ctx, `SELECT time, data FROM (SELECT pos, time, data FROM events
		WHERE thread_id = ? AND kind = ? ORDER BY pos DESC LIMIT ?) ORDER BY pos`, int64(id), kind, n)
	if err != nil {
		return fmt.Errorf("core: %s: %w", kind, err)
	}
	defer rows.Close()
	for rows.Next() {
		var ms int64
		var data []byte
		if err := rows.Scan(&ms, &data); err != nil {
			return fmt.Errorf("core: %s: %w", kind, err)
		}
		fn(time.UnixMilli(ms).UTC(), data)
	}
	return rows.Err()
}

func (a *api) ThreadEvents(ctx context.Context, id control.ThreadID, before uint64, n int) ([]control.Event, error) {
	if _, err := a.checkThread(ctx, control.OpRead, "ThreadEvents", id); err != nil {
		return nil, err
	}
	evs, err := a.c.Store.LastBefore(ctx, id, before, min(n, control.MaxEvents), a.mayRead)
	for i := range evs {
		evs[i] = a.readable(evs[i])
	}
	return evs, err
}

// requestScope is the scope of the thread of request req, a question or an
// approval; "" when there is no such request.
func (c *Core) requestScope(ctx context.Context, req control.RequestID) string {
	var scope string
	if c.Store.DB.QueryRowContext(ctx, `SELECT t.scope FROM requests r JOIN sessions s ON s.id = r.session_id
		JOIN threads t ON t.id = s.thread_id WHERE r.handle = ?`, string(req)).Scan(&scope) == nil {
		return scope
	}
	if c.Store.DB.QueryRowContext(ctx, `SELECT t.scope FROM approvals a JOIN threads t ON t.id = a.asks_in WHERE a.handle = ?`, string(req)).Scan(&scope) == nil {
		return scope
	}
	c.Store.DB.QueryRowContext(ctx, `SELECT t.scope FROM proposals p JOIN threads t ON t.id = p.asks_in WHERE p.handle = ?`, string(req)).Scan(&scope)
	return scope
}

// querier is the store's database or one of its transactions.
type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// openRequest returns the open request of the thread's current session.
func (c *Core) openRequest(ctx context.Context, q querier, id control.ThreadID) (control.Request, bool, error) {
	var (
		r        control.Request
		approval bool
		choices  string
	)
	err := q.QueryRowContext(ctx, `
		SELECT r.handle, r.approval, r.text, r.choices FROM requests r
		WHERE r.state = 'open' AND r.session_id = (
			SELECT s.id FROM sessions s WHERE s.thread_id = ? ORDER BY s.id DESC LIMIT 1)
		ORDER BY r.id DESC LIMIT 1`, int64(id)).Scan(&r.ID, &approval, &r.Text, &choices)
	if errors.Is(err, sql.ErrNoRows) {
		return control.Request{}, false, nil
	}
	if err != nil {
		return control.Request{}, false, fmt.Errorf("core: request: %w", err)
	}
	if approval {
		r.Kind = control.Approval
	}
	var cs []string
	if err := json.Unmarshal([]byte(choices), &cs); err != nil {
		return control.Request{}, false, fmt.Errorf("core: request: %w", err)
	}
	for _, c := range cs {
		r.Choices = append(r.Choices, control.Choice{Label: c, Token: c})
	}
	return r, true, nil
}

// recentSep goes between two text events in recentText: each is a whole
// agent message, and joined without it the end of one message ran into the
// next (#420). It is part of the protocol (ThreadDetail.recent).
const recentSep = "\n\n"

// recentText returns the end of the thread's text output: its text events,
// oldest first, with recentSep between them, cut to its last max bytes at
// the start of a character.
func (c *Core) recentText(ctx context.Context, id control.ThreadID, max int) (string, error) {
	if max <= 0 {
		return "", nil
	}
	rows, err := c.Store.DB.QueryContext(ctx,
		`SELECT data FROM events WHERE thread_id = ? AND kind = 'text' ORDER BY pos DESC`, int64(id))
	if err != nil {
		return "", fmt.Errorf("core: recent output: %w", err)
	}
	defer rows.Close()
	var parts []string
	n := 0
	for n < max && rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return "", err
		}
		var e struct {
			Text string `json:"text"`
		}
		json.Unmarshal(data, &e)
		parts = append(parts, e.Text)
		n += len(e.Text) + len(recentSep)
	}
	slices.Reverse(parts)
	s := strings.Join(parts, recentSep)
	if len(s) > max {
		i := len(s) - max
		for i < len(s) && !utf8.RuneStart(s[i]) {
			i++
		}
		s = s[i:]
	}
	return s, rows.Err()
}

// title is the first line of a prompt, cut to 80 bytes at a character
// boundary.
func title(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	return strings.TrimSpace(cut(line, 80))
}

func (a *api) Start(ctx context.Context, r control.StartRequest) (control.ThreadID, error) {
	return a.start(ctx, r, control.KindOrdinary, nil)
}

// ErrKindKey is returned by Start and StartConfined when the key started a
// thread before that is of another kind than the call's: the thread the
// key names is not the one asked for.
var ErrKindKey = errors.New("the key started a thread of another kind")

// CheckConversationCall authorizes a chat call before its client reads the
// service or records the message. It applies no start-only configuration
// gates: an existing conversation continues when new starts are disabled.
// StartConfined checks those settings when starting.
func (c *Core) CheckConversationCall(caller control.Caller, scope string) error {
	ctx := context.Background()
	a := c.As(caller).(*api)
	if err := a.act(ctx, control.OpStart, "Start", scope); err != nil {
		return err
	}
	return a.subscriptionAccount(ctx, "Start", scope, LoginAccount{Machine: store.LocalMachine, Agent: cmp.Or(c.Scopes[scope].ConversationAgent, c.Agent)})
}

// StartConfined is Start, as caller, for a thread of kind, one of the
// confined ones, whose sessions all run confined (design, section 7.1):
// with no shell, file tools only in its own directory and only the MCP
// servers the runner gives each launch. Its directory is the one dir
// returns, given by Workspaces.Confined instead of a clone, so r.Repo must be
// empty: several threads may be started in one, as a scope's supervisor
// threads are (design, section 7.1, "Its directory and its notes"). dir is
// asked only for a thread that is started now: not for a caller that may
// not start it, nor for a key accepted before. Of the kind
// control.KindSupervisor none starts while another of the scope is open.
// It is not an operation of the control API: only a client inside the
// daemon starts such a thread, so no call sets a thread's kind.
func (c *Core) StartConfined(ctx context.Context, caller control.Caller, r control.StartRequest, kind control.ThreadKind, dir Dir) (control.ThreadID, error) {
	if !kind.Confined() {
		return 0, fmt.Errorf("core: start in %q: a thread of kind %q is not started confined", r.Scope, kind)
	}
	if r.Repo != "" {
		return 0, fmt.Errorf("core: start in %q: a confined thread has no repository", r.Scope)
	}
	if dir == nil {
		return 0, fmt.Errorf("core: start in %q: a confined thread needs its directory", r.Scope)
	}
	return c.As(caller).(*api).start(ctx, r, kind, dir)
}

// Dir returns the directory a confined thread is started in.
type Dir func(ctx context.Context) (string, error)

// InDir is the Dir that returns dir.
func InDir(dir string) Dir {
	return func(context.Context) (string, error) { return dir, nil }
}

// ModelOf returns the model and the effort a session of agent in scope is
// started with when model and effort are asked for, each empty for none:
// the scope's when the scope runs agent, then agent's own section's, then
// the instance's when agent is the default one.
func (c *Core) ModelOf(scope, agent, model, effort string) (string, string) {
	var sc Scope
	if s, ok := c.Scopes[scope]; ok && agent == cmp.Or(s.Agent, c.Agent) {
		sc = s
	}
	var model0, effort0 string
	if agent == c.Agent {
		model0, effort0 = c.Model, c.Effort
	}
	d := c.Agents[agent]
	return cmp.Or(model, sc.Model, d.Model, model0), cmp.Or(effort, sc.Effort, d.Effort, effort0)
}

// checkLocalStart refuses an ordinary start with no permitted destination
// when worker placement is unavailable.
func (c *Core) checkLocalStart(scope string) error {
	sc := c.Scopes[scope]
	if c.Placement == nil && sc.Machines != nil && !slices.Contains(sc.Machines, store.LocalMachine) {
		return fmt.Errorf("core: start in %q: %w; worker placement is not available: %w", scope, errScopeMachineForbidden, session.ErrRefused)
	}
	return nil
}

// explicitStartRefusal distinguishes an unknown or deconfigured machine
// from a configured destination that cannot currently accept the start.
func (c *Core) explicitStartRefusal(ctx context.Context, tx *store.Tx, machine, why string) error {
	cause := errMachineNotConfigured
	if _, ok := c.Placement.Machines[machine]; ok {
		var configured bool
		err := tx.QueryRowContext(ctx, `SELECT configured FROM machines WHERE key = ?`, machine).Scan(&configured)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if configured {
			cause = errMachineRefused
		}
	}
	return fmt.Errorf("core: %w: %s: %w", cause, why, session.ErrRefused)
}

// start is Start, and StartConfined in what in returns when kind is a
// confined one.
func (a *api) start(ctx context.Context, r control.StartRequest, kind control.ThreadKind, in Dir) (control.ThreadID, error) {
	if len(r.Input.ScopeFiles) != 0 {
		return 0, ErrForbidden
	}
	confined := kind.Confined()
	if confined && r.Machine != "" && r.Machine != store.LocalMachine {
		return 0, fmt.Errorf("core: confined threads stay local: %w", session.ErrRefused)
	}
	if err := a.act(ctx, control.OpStart, "Start", r.Scope); err != nil {
		return 0, err
	}
	if err := a.proposalKey("Start", r.Scope, r.Key); err != nil {
		return 0, err
	}
	if r.Research && (!a.caller.Research || confined) {
		return 0, a.refused("Start", r.Scope, "the caller starts no thread without its repository's settings")
	}
	// The title is the first line of what the caller wrote, not its mark.
	name := title(r.Input.Text)
	given := r.Input
	r.Input = a.marked(r.Input)
	sc, ok := a.c.Scopes[r.Scope]
	if !ok || !sc.Enabled {
		a.c.Log.Warn("start refused", "scope", r.Scope, "reason", "scope is not enabled")
		return 0, fmt.Errorf("core: start in %q: %w", r.Scope, ErrDisabled)
	}
	if sc.Unlisted && kind == control.KindSupervisor {
		return 0, a.refused("Start", r.Scope, "the scope has conversations only")
	}
	if sc.Unlisted && !confined && !a.caller.StartUnlisted {
		return 0, a.refused("Start", r.Scope, "ordinary starts require a configured scope")
	}
	chosen := cmp.Or(r.Agent, sc.Agent, a.c.Agent)
	if confined {
		chosen = cmp.Or(r.Agent, a.c.Agent)
	}
	// Before anything else about the agent, a proposal included: a start
	// that names one the instance does not run, or that local's
	// machines[].agents forbids an ordinary thread, says which it may name.
	if !a.c.knownAgent(chosen) {
		_, agents := a.c.WorkerAgents(r.Scope)
		a.c.Log.Warn("start refused", "scope", r.Scope, "agent", chosen, "reason", "unknown agent")
		return 0, fmt.Errorf("core: start in %q: agent %q is not one this scope may start threads on (it may use: %s): %w",
			r.Scope, chosen, agentList(agents), control.ErrUnknownAgent)
	}
	if !confined && a.c.localForbids(chosen) {
		_, agents := a.c.WorkerAgents(r.Scope)
		a.c.Log.Warn("start refused", "scope", r.Scope, "agent", chosen, "reason", "not permitted by local's machines[].agents")
		return 0, fmt.Errorf("core: start in %q: agent %q is not permitted by local's machines[].agents (it may use: %s): %w: %w",
			r.Scope, chosen, agentList(agents), control.ErrUnknownAgent, session.ErrRefused)
	}
	loginMachine := r.Machine
	if confined {
		loginMachine = store.LocalMachine
	}
	subscriptionAllowed, loginErr := a.subscriptionDestinations(ctx, "Start", r.Scope, chosen, loginMachine)
	if loginErr != nil {
		return 0, loginErr
	}
	if subscriptionAllowed, loginErr = a.approvedDestinations(ctx, r.Scope, chosen, loginMachine, subscriptionAllowed); loginErr != nil {
		return 0, loginErr
	}
	if r.Research && (a.c.CanOmitProjectSettings == nil || !a.c.CanOmitProjectSettings(chosen)) {
		return 0, fmt.Errorf("core: settings-free research is unsupported by agent %q: it cannot omit the repository's project settings; no worker was created: %w", chosen, session.ErrRefused)
	}
	// An approved proposal's call names the effort the proposal showed:
	// one asked for, checked here when it was proposed, or the config's.
	if r.Effort != "" && !slices.Contains(control.Efforts, r.Effort) && a.caller.Via != control.ViaProposal {
		return 0, fmt.Errorf("core: start in %q: effort %q: %w", r.Scope, r.Effort, control.ErrUnknownEffort)
	}
	model, effort := a.c.ModelOf(r.Scope, chosen, r.Model, r.Effort)
	// The key is per scope, so a caller cannot reach another scope's thread
	// by reusing its key. Starts with one key run one at a time, so the
	// owner is asked for one thread only.
	inboxKey := "start:" + r.Scope + "\x00" + r.Key
	defer a.c.locks.lock(inboxKey)()
	if id, ok, err := a.c.started(ctx, inboxKey); err != nil || ok {
		if err != nil {
			return id, err
		}
		return id, a.c.sameKind(ctx, id, kind)
	}
	propose, err := a.outsideProposal(ctx)
	if err != nil {
		return 0, err
	}
	// An accepted key returned above. Resolve once for every genuinely new
	// start; both proposal routes below retain this exact chosen effort.
	preferred, preferenceErr := a.workerEffortForStart(ctx, r, chosen, confined, effort)
	if preferenceErr != nil {
		return 0, preferenceErr
	}
	effort = preferred
	if propose && !confined {
		// Nothing starts: a person decides (Caller.Propose).
		p := r
		p.Input = given
		return 0, a.proposeStart(ctx, p, chosen, model, effort)
	}
	if !confined {
		if err := a.c.checkLocalStart(r.Scope); err != nil {
			return 0, err
		}
	}
	if a.c.Placement == nil && r.Machine != "" && r.Machine != store.LocalMachine {
		return 0, fmt.Errorf("core: %w: %w", errMachineNotConfigured, session.ErrRefused)
	}
	var observations map[string]placement.Observation
	var unlockPlacement func()
	var copiesDone func(bool)
	if !confined && a.c.Placement != nil {
		unlockPlacement = sync.OnceFunc(a.c.locks.lock("machine-placement"))
		defer unlockPlacement()
		observations = a.c.placementObservations(ctx, chosen)
		filterSubscriptionMachines(observations, subscriptionAllowed)
		if r.Machine != "" {
			if err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
				key, why, err := a.c.choosePlacement(ctx, tx, r.Scope, chosen, r.Machine, 0, observations)
				if err == nil && key == "" {
					return a.c.explicitStartRefusal(ctx, tx, r.Machine, why)
				}
				return err
			}); err != nil {
				return 0, err
			}
		}
	}
	if kind == control.KindSupervisor {
		// A scope's supervisor has one own thread open at a time: none
		// starts while another is open, or is being reopened (ReopenThread
		// takes the same lock).
		defer a.c.locks.lock(supervisorLock(r.Scope))()
		other, err := openSupervisor(ctx, a.c.Store.DB, r.Scope, 0)
		if err != nil {
			return 0, err
		}
		if other != 0 {
			a.c.Log.Warn("start refused", "scope", r.Scope, "reason", "another supervisor's own thread of the scope is open", "open", int64(other))
			return 0, fmt.Errorf("core: start in %q: thread %d: %w: %w", r.Scope, other, errSupervisorThreadOpen, session.ErrRefused)
		}
	}
	if confined && r.Thread != "" {
		if err := a.c.checkConfinedLink(ctx, control.LinkRef{Client: sc.Owner, Channel: r.Scope, Thread: r.Thread}, kind, r.Scope); err != nil {
			return 0, err
		}
	}
	// Before anything is made: a stopped input opens no chat thread and
	// no workspace. A key accepted before, above, runs no hook again.
	if r.Input, err = a.inputHooks(ctx, "Start", 0, r.Scope, r.Input); err != nil {
		return 0, err
	}
	var dir string
	if confined {
		if dir, err = in(ctx); err != nil {
			return 0, err
		}
		if dir == "" {
			return 0, fmt.Errorf("core: start in %q: a confined thread needs its directory", r.Scope)
		}
	}

	// The first link: in the scope's own channel, of the scope's owner.
	link := control.LinkRef{Client: sc.Owner, Channel: r.Scope, Thread: r.Thread}
	opened := false
	if r.Thread == "" {
		owner, ok := a.c.Owners[sc.Owner]
		if !ok {
			return 0, fmt.Errorf("core: start in %q: no owner %q", r.Scope, sc.Owner)
		}
		l, made, err := owner.NewThread(ctx, r.Scope, r.Key, name)
		if err != nil {
			return 0, fmt.Errorf("core: start in %q: owner: %w", r.Scope, err)
		}
		if l.Client != sc.Owner || l.Channel != r.Scope || l.Thread == "" {
			return 0, fmt.Errorf("core: start in %q: owner %q returned a link elsewhere: %s %s %s", r.Scope, sc.Owner, l.Client, l.Channel, l.Thread)
		}
		link, opened = l, made
		if confined && !opened {
			if err := a.c.checkConfinedLink(ctx, link, kind, r.Scope); err != nil {
				return 0, err
			}
		}
	}

	var (
		id        control.ThreadID
		sessionID int64
		waits     bool // a conversation that finds no place: it is started by GiveWaiting
		// A conversation called while its supervisor's usage limit stops
		// it: its agent is not launched, and the call is kept for the
		// supervisor's first wake after the stop (limitHeldTx). The
		// conversation's next input after that launches it.
		held bool
	)
	errDup := errors.New("the key was accepted before")
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		if !confined {
			if err := a.outsideCheck(ctx, tx); err != nil {
				return err
			}
		}
		now := time.Now().UnixMilli()
		state, launch := control.Creating, 1
		var machine any = store.LocalMachine
		var placementReason string
		placementWait := false
		if !confined && a.c.Placement != nil {
			key, why, err := a.c.choosePlacement(ctx, tx, r.Scope, chosen, r.Machine, 0, observations)
			if err != nil {
				return err
			}
			placementReason = why
			if key != "" && r.Machine == "" {
				var earlier int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pending_placements`).Scan(&earlier); err != nil {
					return err
				}
				if earlier > 0 {
					key = ""
					placementReason = "earlier automatic starts are waiting"
				}
			}
			if key == "" {
				if r.Machine != "" {
					return a.c.explicitStartRefusal(ctx, tx, r.Machine, why)
				}
				machine, state, launch, placementWait = nil, control.Asleep, 0, true
			} else {
				machine = key
			}
		}
		if kind == control.KindConversation {
			var err error
			if held, err = limitStoppedTx(ctx, tx, r.Scope, 0); err != nil {
				return err
			}
			if held && a.caller.NoAnswer {
				return fmt.Errorf("core: start in %q: its supervisor's usage limit stops it: %w", r.Scope, ErrBusy)
			}
			if !held {
				if waits, err = a.c.noPlace(ctx, tx, r.Scope); err != nil {
					return err
				}
			}
			if waits || held {
				state, launch = control.Asleep, 0
			}
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO threads (scope, key, title, repo, started_by, state, created_at, updated_at, confined, kind, no_project_settings, machine) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Scope, link.Thread, name, r.Repo, string(a.caller.Principal), string(state), now, now, confined, string(kind), r.Research, machine)
		if err != nil {
			return fmt.Errorf("core: create thread: %w", err)
		}
		thread, _ := res.LastInsertId()
		id = control.ThreadID(thread)
		if err := a.home(ctx, tx, id, r.Scope); err != nil {
			return err
		}
		ref, _ := json.Marshal(id)
		ok, err := tx.Accept(ctx, inboxKey, ref)
		if err != nil {
			return err
		}
		if !ok {
			return errDup // nothing of this call is kept
		}
		// The first link, with the thread. A conversation links to one
		// thread at most, so a second thread in it is refused here.
		// Only a conversation confirmed as made by the owner includes earlier
		// messages. An existing or unknown creator starts at the message that
		// asked for the start, by the service's clock, so that what was
		// written after it and before this commit is input (#1414); without
		// one, at this link.
		var since int64
		if !opened {
			since = now
			if !r.Since.IsZero() && r.Since.UnixMilli() > 0 {
				since = r.Since.UnixMilli()
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO links (thread_id, client, channel, thread, made_by, created_at, since, opened) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			thread, link.Client, link.Channel, link.Thread, string(a.caller.Principal), now, since, opened); err != nil {
			return fmt.Errorf("core: create thread: link %s %s %s: %w", link.Client, link.Channel, link.Thread, err)
		}
		// The first input came through the first link when the client that
		// opened it relayed the start; a start from elsewhere, such as the
		// supervisor's, came through no link.
		r.Input.Link = nil
		if client, _, ok := people.Split(a.caller.From); ok && client == link.Client {
			first := link
			r.Input.Link = &first
		}
		r.Input.Via = a.caller.Via
		// A confined thread's directory is known now, so a daemon that dies
		// before the launch recovers it in the same one.
		first := FirstInput{Webhook: a.caller.Webhook, AcceptedOperation: control.OpStart, Principal: a.caller.Principal, From: a.caller.From, Key: r.Key, Text: r.Input.Text, Link: r.Input.Link,
			Before: r.Input.Before, After: r.Input.After, Via: r.Input.Via, Dir: dir, Attachments: r.Input.Attachments, Files: r.Input.Files, Outside: r.Input.Outside}
		kept := first
		// cut: the session's first input stands empty while the real one
		// waits for a place or is held; a placement wait keeps it there.
		cut := waits || held
		if cut {
			first = FirstInput{Dir: dir}
		}
		fi, _ := json.Marshal(first)
		res, err = tx.ExecContext(ctx,
			`INSERT INTO sessions (thread_id, agent, state, model, effort, first_input, launch, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			thread, chosen, string(state), model, effort, string(fi), launch, now, now)
		if err != nil {
			return fmt.Errorf("core: create session: %w", err)
		}
		sessionID, _ = res.LastInsertId()
		sessionID, err = a.c.newAttachmentSession(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		if inputCopies(r.Input.Attachments) {
			if confined || machine != store.LocalMachine {
				return refusedInputCopies()
			}
			r.Input, copiesDone, err = a.c.prepareStartCopies(ctx, tx, sessionID, r.Key, r.Input)
			if err != nil {
				return err
			}
			first.Attachments, first.Files = nil, r.Input.Files
			kept.Attachments, kept.Files = nil, r.Input.Files
			fi, err = json.Marshal(first)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE sessions SET first_input=? WHERE id=?`, string(fi), sessionID); err != nil {
				return err
			}
		}
		if !confined && a.c.Placement != nil {
			if placementWait {
				data, err := json.Marshal(placementRequest{Caller: a.caller, Approver: a.approver})
				if err != nil {
					return err
				}
				if err := tx.PutPendingPlacement(ctx, store.PendingPlacement{Thread: thread, Agent: chosen, Data: string(data), Reason: placementReason, CreatedAt: now}); err != nil {
					return err
				}
				waits = true
			} else if err := reservePlacement(ctx, tx, thread, machine.(string), chosen, a.c.now()); err != nil {
				return err
			}

		}
		line, err := inputMark(ctx, tx, id, sessionID, r.Input.Outside)
		if err != nil {
			return err
		}
		if line != "" {
			// The first input begins with the outside line, as any later
			// input of a marked conversation does. An input that waits for
			// a place is a confined thread's, whose launch adds the line of
			// the marks it has by then.
			if !cut {
				first.Context = line + first.Context
				if fi, err = json.Marshal(first); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `UPDATE sessions SET first_input=? WHERE id=?`, string(fi), sessionID); err != nil {
					return err
				}
			}
		}
		d := map[string]any{"thread": thread, "session": sessionID, "repo": r.Repo,
			"principal": string(a.caller.Principal), "model": model, "effort": effort, "kind": string(kind)}
		if a.caller.From != "" {
			d["from"] = a.caller.From
		}
		if a.caller.Via != "" {
			d["via"] = a.caller.Via // since protocol 3.26
		}
		if r.Research {
			d["research"] = true // since protocol 3.34
		}
		data, _ := json.Marshal(d)
		_, err = tx.Append(ctx, control.Event{Thread: id, Scope: r.Scope, Time: a.c.now(), Kind: "thread_created", Data: data})
		if err == nil && !confined && a.c.Placement != nil {
			machineKey := ""
			if machine != nil {
				machineKey = machine.(string)
			}
			err = placementEvent(ctx, tx, id, machineKey, placementReason, placementWait, a.c.now())
		}
		if err == nil && held {
			return a.c.holdTx(ctx, tx, r.Scope, id, a.caller, r.Input)
		}
		if err != nil || !waits || placementWait {
			return err
		}
		return keep(ctx, tx, id, kept, a.caller.NoAnswer)
	})
	// The machine choice and capacity reservation are durable together. No
	// other scope needs to wait for this session's workspace or agent I/O.
	if unlockPlacement != nil {
		unlockPlacement()
	}
	if copiesDone != nil {
		retain := err == nil
		if !retain {
			// A failed commit response is not proof that no receipt exists.
			// Retain copies on any uncertainty (or session-number reuse).
			check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			var exists bool
			qerr := a.c.Store.DB.QueryRowContext(check, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?)`, sessionID).Scan(&exists)
			cancel()
			retain = qerr != nil || exists
		}
		copiesDone(retain)
	}
	if errors.Is(err, errOutsideChanged) {
		p := r
		p.Input = given
		return 0, a.proposeStart(ctx, p, chosen, model, effort)
	}
	if errors.Is(err, errDup) { // a concurrent call with the same key won
		id, _, err := a.c.started(ctx, inboxKey)
		if err != nil {
			return id, err
		}
		return id, a.c.sameKind(ctx, id, kind)
	}
	if err != nil {
		return 0, err
	}
	if held {
		a.c.Log.Info("a call to the supervisor kept for its next wake: its agent's usage limit stops it", "scope", r.Scope, "thread", int64(id))
		return id, nil
	}
	if waits {
		a.c.places.tell()
		return id, nil
	}

	if err := a.c.launch(ctx, Launch{Webhook: a.caller.Webhook, AcceptedOperation: control.OpStart, Session: sessionID, Thread: id, Agent: chosen,
		Model: model, Effort: effort, Principal: a.caller.Principal, From: a.caller.From, Key: r.Key, Input: r.Input,
		Confined: confined, Dir: dir}, r.Repo); err != nil {
		return id, err
	}
	return id, nil
}

// ConfinedSession is a session of a thread started confined.
type ConfinedSession struct {
	Session int64
	Thread  control.ThreadID
	Scope   string
	Kind    control.ThreadKind
}

// LiveConfined returns the sessions of threads started confined whose agent
// may be running or about to run: creating, idle, running or waiting.
func (c *Core) LiveConfined(ctx context.Context) ([]ConfinedSession, error) {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT s.id, t.id, t.scope, t.kind FROM sessions s JOIN threads t ON t.id = s.thread_id
		WHERE t.confined = 1 AND s.state IN (?, ?, ?, ?) ORDER BY s.id`,
		string(control.Creating), string(control.Idle), string(control.Running), string(control.Waiting))
	if err != nil {
		return nil, fmt.Errorf("core: confined sessions: %w", err)
	}
	defer rows.Close()
	var out []ConfinedSession
	for rows.Next() {
		var s ConfinedSession
		if err := rows.Scan(&s.Session, &s.Thread, &s.Scope, &s.Kind); err != nil {
			return nil, fmt.Errorf("core: confined sessions: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SupervisorThread returns the supervisor's own thread of scope, and its
// state: the one that is neither closed nor removed, of which a scope has
// one at a time; else the newest one, closed or removed; 0 when there is
// none. The open one is the scope's also when it is an older one that was
// reopened (ReopenThread). A conversation or a look-up is never taken for
// it.
func (c *Core) SupervisorThread(ctx context.Context, scope string) (control.ThreadID, control.State, error) {
	var (
		id    int64
		state string
	)
	err := c.Store.DB.QueryRowContext(ctx, `SELECT id, state FROM threads WHERE scope = ? AND kind = ?
		ORDER BY state IN (?, ?), id DESC LIMIT 1`,
		scope, string(control.KindSupervisor), string(control.Closed), string(control.Removed)).Scan(&id, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("core: the supervisor's own thread of %q: %w", scope, err)
	}
	return control.ThreadID(id), control.State(state), nil
}

// Kind returns the kind of thread id.
func (c *Core) Kind(ctx context.Context, id control.ThreadID) (control.ThreadKind, error) {
	var kind control.ThreadKind
	err := c.Store.DB.QueryRowContext(ctx, `SELECT kind FROM threads WHERE id = ?`, int64(id)).Scan(&kind)
	if err != nil {
		return "", fmt.Errorf("core: thread %d: %w", id, readFailed(err))
	}
	return kind, nil
}

// Confined reports whether thread id was started confined, as a
// supervisor's thread is.
func (c *Core) Confined(ctx context.Context, id control.ThreadID) (bool, error) {
	var confined bool
	err := c.Store.DB.QueryRowContext(ctx, `SELECT confined FROM threads WHERE id = ?`, int64(id)).Scan(&confined)
	if err != nil {
		return false, fmt.Errorf("core: thread %d: %w", id, err)
	}
	return confined, nil
}

// SentTo returns the thread that a Send in scope took key for, and false
// when no Send took it. It is no operation of the control API: the
// supervisor's waker asks it about a wake's key from before the key named
// its thread (#443).
func (c *Core) SentTo(ctx context.Context, scope, key string) (control.ThreadID, bool, error) {
	var data []byte
	err := c.Store.DB.QueryRowContext(ctx, `SELECT data FROM inbox WHERE key = ?`, "send:"+scope+"\x00"+key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("core: send key: %w", err)
	}
	var d struct{ Thread control.ThreadID }
	if err := json.Unmarshal(data, &d); err != nil {
		return 0, false, fmt.Errorf("core: send key: %w", err)
	}
	return d.Thread, true, nil
}

// StartMade returns the thread that a Start in scope with key made, as it
// was called or as the proposal it made in asksIn was approved; 0 for
// none. proposed is the state of that proposal, or empty for none.
func (c *Core) StartMade(ctx context.Context, scope, key string, asksIn control.ThreadID) (id control.ThreadID, proposed string, err error) {
	id, ok, err := c.started(ctx, "start:"+scope+"\x00"+key)
	if err != nil || ok {
		return id, "", err
	}
	var handle string
	err = c.Store.DB.QueryRowContext(ctx, `SELECT handle, state FROM proposals WHERE asks_in = ? AND ask_key = ?`,
		int64(asksIn), "start:"+key).Scan(&handle, &proposed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("core: proposal: %w", err)
	}
	id, _, err = c.started(ctx, "start:"+scope+"\x00"+ProposalKeyPrefix+handle)
	return id, proposed, err
}

// sameKind refuses a key that started a thread before whose kind is not
// the one asked for now: an ordinary Start never returns a supervisor's
// thread, and StartConfined never a thread of another kind.
func (c *Core) sameKind(ctx context.Context, id control.ThreadID, kind control.ThreadKind) error {
	was, err := c.Kind(ctx, id)
	if err != nil {
		return err
	}
	if was != kind {
		c.Log.Warn("start refused", "thread", int64(id), "reason", ErrKindKey.Error())
		return fmt.Errorf("core: start: thread %d: %w", id, ErrKindKey)
	}
	return nil
}

// launch makes the workspace of a new session, unless l.Dir names it, and
// starts its agent; a confined session's directory, l.Dir, is always
// given by Workspaces.Confined. A failure is recorded as the session's end.
func (c *Core) launch(ctx context.Context, l Launch, repo string) error {
	defer c.locks.lock(fmt.Sprintf("launch:%d", l.Session))()
	f, pending, err := c.pendingFirstInput(ctx, l.Session)
	if err != nil || !pending || f.Wake || f.Key != l.Key {
		return err
	}
	// Another handoff may have recorded workspace progress while we waited.
	l.Webhook = f.Webhook
	l.AcceptedOperation = f.AcceptedOperation
	l.Dir, l.Principal, l.From, l.Key, l.Input, l.Context = f.Dir, f.Principal, f.From, f.Key, f.Input(), f.Context
	l.placed, l.NoInput = f.Placed, f.NoInput
	return c.launchLocked(ctx, l, repo)
}

func (c *Core) launchLocked(ctx context.Context, l Launch, repo string) error {
	// Recovery can overlap the original start, including implicit-local mode.
	var launch int
	var state string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT launch,state FROM sessions WHERE id=?`, l.Session).Scan(&launch, &state); err != nil {
		return err
	}
	if launch == 0 || state != "creating" {
		return nil
	}
	var err error
	var raw string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT first_input FROM sessions WHERE id=?`, l.Session).Scan(&raw); err != nil {
		return err
	}
	var initial FirstInput
	if err := json.Unmarshal([]byte(raw), &initial); err != nil {
		return err
	}
	if initial.PreviousSession != 0 {
		retire, ok := c.Runner.(interface {
			Retire(context.Context, int64) error
		})
		if !ok {
			return fmt.Errorf("core: the runner cannot retire the previous session")
		}
		if err := retire.Retire(ctx, initial.PreviousSession); err != nil {
			return c.waitForMachine(ctx, l.Session, fmt.Errorf("ending the previous session: %w: %w", err, ErrPlacementWait))
		}
	}
	if err := c.AdmitSession(ctx, l.Session); err != nil {
		return c.waitForMachine(ctx, l.Session, err)
	}
	var machine string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT coalesce(machine,'') FROM threads WHERE id=?`, int64(l.Thread)).Scan(&machine); err != nil {
		return err
	}
	remote := machine != store.LocalMachine
	if remote {
		maker, ok := c.Runner.(interface {
			MakeRemoteWorkspace(context.Context, int64, string) (string, error)
		})
		if !ok {
			return fmt.Errorf("core: owning machine has no workspace implementation")
		}
		if l.Dir == "" {
			l.Dir, err = maker.MakeRemoteWorkspace(ctx, l.Session, repo)
			if err != nil {
				return c.waitForMachine(ctx, l.Session, err)
			}
		}
	}
	record := func(f FirstInput) error {
		f.Webhook = l.Webhook
		f.AcceptedOperation, f.NoInput = l.AcceptedOperation, l.NoInput
		f.Principal, f.From, f.Key, f.Text, f.Context, f.Link = l.Principal, l.From, l.Key, l.Input.Text, l.Context, l.Input.Link
		f.Before, f.After, f.Via = l.Input.Before, l.Input.After, l.Input.Via
		f.Attachments, f.Files = l.Input.Attachments, l.Input.Files
		return c.Store.Update(ctx, func(tx *store.Tx) error {
			if err := tx.QueryRowContext(ctx, `SELECT outside_key FROM sessions WHERE id = ?`, l.Session).Scan(&f.ConversationKey); err != nil {
				return err
			}
			fi, _ := json.Marshal(f)
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET first_input = ? WHERE id = ?`, string(fi), l.Session); err != nil {
				return err
			}
			if f.Dir == "" {
				return nil
			}
			// Where the thread's workspace is, read from here on.
			_, err := tx.ExecContext(ctx, `UPDATE threads SET workspace = ? WHERE id = ?`, f.Dir, int64(l.Thread))
			return err
		})
	}
	if remote {
		if err := record(FirstInput{Dir: l.Dir}); err != nil {
			return err
		}
	}
	if l.Confined {
		// No clone: its directory, made empty only if it is not there yet.
		if l.Dir, err = c.Workspaces.Confined(ctx, l.Thread, l.Dir); err == nil {
			err = record(FirstInput{Dir: l.Dir})
		}
	}
	if !remote && l.Dir == "" && l.placed != nil && err == nil {
		// A Make before the daemon died may have put it in place.
		var ok bool
		if l.Dir, ok, err = c.Workspaces.Adopt(ctx, l.Thread, *l.placed); err == nil && ok {
			err = record(FirstInput{Dir: l.Dir})
		}
	}
	if !remote && l.Dir == "" && err == nil {
		l.Dir, err = c.Workspaces.Make(ctx, l.Thread, repo, func(p Placement) error {
			return record(FirstInput{Placed: &p})
		})
		if err == nil {
			// A daemon that dies before the agent starts finds it again.
			err = record(FirstInput{Dir: l.Dir})
		}
	}
	if err == nil && len(l.Input.Attachments) > 0 {
		l.Input, err = c.resolveAttachments(ctx, l.Session, l.From, l.Key, l.Input, nil)
		if err == nil {
			err = record(FirstInput{Dir: l.Dir})
		}
	}
	if err == nil {
		err = c.Runner.Start(ctx, l)
	}
	if err != nil && (remote || errors.Is(err, ErrPlacementWait) || c.uncertainLocalLaunch(ctx, l.Session)) {
		return c.waitForMachine(ctx, l.Session, err)
	}
	if err != nil {
		// The thread exists; its session failed to start.
		if ferr := c.Machine.Apply(ctx, l.Session, session.Input{Kind: session.Exit, Reason: "start: " + err.Error()}); ferr != nil {
			c.Log.Error("recording a failed start", "session", l.Session, "err", ferr)
		}
		return fmt.Errorf("core: start: %w", err)
	}
	return nil
}

// resume starts the agent of a woken session. A failure is recorded as the
// session's end.
func (c *Core) resume(ctx context.Context, sid int64, f FirstInput) error {
	defer c.locks.lock(fmt.Sprintf("launch:%d", sid))()
	current, pending, err := c.pendingFirstInput(ctx, sid)
	if err != nil || !pending || !current.Wake || current.NoInput || current.Key != f.Key || current.Principal != f.Principal {
		return err
	}
	return c.resumeLocked(ctx, sid, current)
}

func (c *Core) resumeLocked(ctx context.Context, sid int64, f FirstInput) error {
	var launch int
	var state string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT launch,state FROM sessions WHERE id=?`, sid).Scan(&launch, &state); err != nil {
		return err
	}
	if launch == 0 || state != "creating" {
		return nil
	}
	if err := c.AdmitSession(ctx, sid); err != nil {
		return c.waitForMachine(ctx, sid, err)
	}
	// The input as it was given: nothing of an earlier launch's progress.
	f = FirstInput{Webhook: f.Webhook, AcceptedOperation: f.AcceptedOperation, Principal: f.Principal, From: f.From, Key: f.Key, Text: f.Text, Wake: true, Link: f.Link, Via: f.Via,
		Context: f.Context, Before: f.Before, After: f.After, Attachments: f.Attachments, Files: f.Files, Outside: f.Outside, ConversationKey: f.ConversationKey}
	if err := c.Runner.Resume(ctx, sid, f); err != nil {
		var machine string
		if e := c.Store.DB.QueryRowContext(ctx, `SELECT t.machine FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE s.id=?`, sid).Scan(&machine); e != nil {
			return e
		}
		if errors.Is(err, ErrPlacementWait) || machine != store.LocalMachine || c.uncertainLocalLaunch(ctx, sid) {
			return c.waitForMachine(ctx, sid, err)
		}
		if ferr := c.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "resume: " + err.Error()}); ferr != nil {
			c.Log.Error("recording a failed resume", "session", sid, "err", ferr)
		}
		return fmt.Errorf("resume: %w", err)
	}
	return nil
}

// wake serializes no-input attachment wakes with recovery and the other
// launch paths. A completed wake must not resume its newly running agent.
func (c *Core) wake(ctx context.Context, sid int64, principal control.Principal) error {
	defer c.locks.lock(fmt.Sprintf("launch:%d", sid))()
	f, pending, err := c.pendingFirstInput(ctx, sid)
	if err != nil || !pending || !f.Wake || !f.NoInput || f.Principal != principal {
		return err
	}
	return c.wakeLocked(ctx, sid, f.Principal)
}

// pendingFirstInput is read with the session launch lock held. Direct callers
// must not replay their metadata over a newer accepted intent after waiting.
func (c *Core) pendingFirstInput(ctx context.Context, sid int64) (FirstInput, bool, error) {
	var raw string
	err := c.Store.DB.QueryRowContext(ctx, `SELECT first_input FROM sessions WHERE id=? AND state='creating' AND launch IN (1,2)`, sid).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return FirstInput{}, false, nil
	}
	if err != nil {
		return FirstInput{}, false, err
	}
	var f FirstInput
	err = json.Unmarshal([]byte(raw), &f)
	return f, err == nil, err
}

func (c *Core) wakeLocked(ctx context.Context, sid int64, principal control.Principal) error {
	var launch int
	var state string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT launch,state FROM sessions WHERE id=?`, sid).Scan(&launch, &state); err != nil {
		return err
	}
	if launch == 0 || state != "creating" {
		return nil
	}
	return c.Runner.Wake(ctx, sid, principal)
}

// Recover hands the runner what the core committed and a daemon that died
// did not hand over: the agent of a started or woken session that was
// never launched; in a scope that left the config, that start fails. Input
// and answers for running agents are handed over by the runner when it
// reconnects. Call it after the runner has reconnected.
func (c *Core) Recover(ctx context.Context) error {
	if err := c.retireConversationLimits(ctx); err != nil {
		return fmt.Errorf("core: retire conversation limits: %w", err)
	}
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT s.id, t.id
		FROM sessions s JOIN threads t ON t.id = s.thread_id WHERE s.state = ? AND s.launch IN (1, 2) AND NOT EXISTS(SELECT 1 FROM pending_placements p WHERE p.thread_id=t.id) ORDER BY s.id`, string(control.Creating))
	if err != nil {
		return fmt.Errorf("core: recover: %w", err)
	}
	type todo struct {
		session int64
		thread  control.ThreadID
	}
	var found []todo
	for rows.Next() {
		var x todo
		if err := rows.Scan(&x.session, &x.thread); err != nil {
			rows.Close()
			return fmt.Errorf("core: recover: %w", err)
		}
		found = append(found, x)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("core: recover: %w", err)
	}
	for _, x := range found {
		if err := c.recoverSession(ctx, x.session, x.thread); err != nil {
			return err
		}
	}
	return nil
}

func (c *Core) recoverSession(ctx context.Context, sid int64, thread control.ThreadID) error {
	// A newer Send or Attach may have been accepted while recovery waited.
	// Reconstruct the current intent only after serializing with every runner
	// handoff, and keep that session lock through revalidation and execution.
	defer c.locks.lock(fmt.Sprintf("launch:%d", sid))()
	l := Launch{Session: sid, Thread: thread}
	var repo, scope, raw string
	err := c.Store.DB.QueryRowContext(ctx, `SELECT s.agent,s.model,s.effort,s.first_input,t.repo,t.confined,t.scope FROM sessions s JOIN threads t ON t.id=s.thread_id
		WHERE s.id=? AND s.state='creating' AND s.launch IN (1,2) AND NOT EXISTS(SELECT 1 FROM pending_placements p WHERE p.thread_id=t.id)`, sid).
		Scan(&l.Agent, &l.Model, &l.Effort, &raw, &repo, &l.Confined, &scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("core: recover: %w", err)
	}
	var f FirstInput
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		c.Log.Error("first input unreadable", "session", sid, "err", err)
		return nil
	}
	if c.Placement != nil && !l.Confined {
		allowed, err := c.RevalidatePlacementLaunch(ctx, sid)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
	}
	if sc, ok := c.Scopes[scope]; !ok || !sc.Enabled {
		// Nothing starts in a scope that left the config: its start
		// failed, as the thread's reader sees.
		c.Log.Warn("a start is not made after a restart", "session", sid, "scope", scope, "reason", "the scope is not in the config")
		if err := c.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "start: the scope is not in the config"}); err != nil {
			c.Log.Error("recording a failed start", "session", sid, "err", err)
		}
		return nil
	}
	if f.Wake && f.NoInput {
		if err = c.wakeLocked(ctx, sid, f.Principal); err != nil {
			if c.Placement != nil {
				return c.waitForMachine(ctx, sid, err)
			}
			if ferr := c.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "resume: " + err.Error()}); ferr != nil {
				c.Log.Error("recording a failed resume", "session", sid, "err", ferr)
			}
		}
	} else if f.Wake {
		err = c.resumeLocked(ctx, sid, f)
	} else {
		l.Webhook = f.Webhook
		l.AcceptedOperation = f.AcceptedOperation
		l.Dir, l.Principal, l.From, l.Key, l.Input, l.Context = f.Dir, f.Principal, f.From, f.Key, f.Input(), f.Context
		l.placed, l.NoInput = f.Placed, f.NoInput
		err = c.launchLocked(ctx, l, repo)
	}
	if err != nil {
		c.Log.Error("recovering a session", "session", sid, "err", err)
	}
	return nil
}

// Workspace reads the state of the thread's workspace. The workspace is the
// one its newest session that has one runs in.
// Limits returns what the session machine kept in agent_limits, by agent.
func (a *api) Limits(ctx context.Context) ([]control.AgentLimits, error) {
	if err := a.check(control.OpRead, "Limits", ""); err != nil {
		return nil, err
	}
	// The current public API has no machine/directory dimension. Preserve its
	// local view using the newest local report per agent, never a sum of
	// allowances from different installations or configuration directories.
	// Observation age is independent of which directory last reported.
	rows, err := a.c.Store.DB.QueryContext(ctx, `SELECT agent, at, every, windows FROM (
		SELECT agent, at, every, windows, row_number() OVER (PARTITION BY agent ORDER BY report_at DESC, config_dir) AS rank
		FROM agent_limits WHERE machine = 'local') WHERE rank = 1 ORDER BY agent`)
	if err != nil {
		return nil, fmt.Errorf("core: limits: %w", err)
	}
	defer rows.Close()
	out := []control.AgentLimits{}
	for rows.Next() {
		var (
			l         control.AgentLimits
			at, every int64
			ws        []byte
		)
		if err := rows.Scan(&l.Agent, &at, &every, &ws); err != nil {
			return nil, fmt.Errorf("core: limits: %w", err)
		}
		if err := json.Unmarshal(ws, &l.Windows); err != nil {
			return nil, fmt.Errorf("core: limits of %s: %w", l.Agent, err)
		}
		l.At, l.Every = time.UnixMilli(at), every/1000
		out = append(out, l)
	}
	return out, rows.Err()
}

func (a *api) Workspace(ctx context.Context, id control.ThreadID) (control.WorkspaceState, error) {
	if _, err := a.checkThread(ctx, control.OpRead, "Workspace", id); err != nil {
		return control.WorkspaceState{}, err
	}
	if err := a.c.requireLocalWorkspace(ctx, id); err != nil {
		return control.WorkspaceState{}, err
	}
	dir, err := a.c.workspaceDir(ctx, id)
	if err != nil {
		return control.WorkspaceState{}, err
	}
	st, err := a.c.Workspaces.State(ctx, dir)
	if err != nil {
		return control.WorkspaceState{}, fmt.Errorf("core: workspace of %v: %w", id, err)
	}
	return st, nil
}

// terminalSessionCheck is how often a Terminal stream looks whether the
// thread has a new current session, as after a session was replaced.
const terminalSessionCheck = 500 * time.Millisecond

// Terminal streams the terminal of the thread's current session. When the
// thread gets a new session, the stream goes on with it, starting with a
// chunk marked Reset; it ends when the new session has no terminal. A
// caller that may not read text (NoText) is refused: the terminal shows
// the prompts and the agent's output.
func (a *api) Terminal(ctx context.Context, id control.ThreadID, run string, after uint64) (<-chan control.TerminalChunk, error) {
	scope, err := a.checkThread(ctx, control.OpRead, "Terminal", id)
	if err != nil {
		return nil, err
	}
	if a.caller.NoText {
		return nil, a.refused("Terminal", scope, "the caller may not read text")
	}
	sid, _, err := a.c.current(ctx, a.c.Store.DB, id)
	if err != nil {
		return nil, err
	}
	sctx, stop := context.WithCancel(ctx)
	in, err := a.c.Runner.Terminal(sctx, sid, run, after)
	if err != nil {
		stop()
		return nil, err
	}
	out := make(chan control.TerminalChunk)
	go func() {
		defer func() {
			stop()
			for range in { // the child may still be finishing a store read
			}
			close(out)
		}()
		tick := time.NewTicker(terminalSessionCheck)
		defer tick.Stop()
		for {
			select {
			case ch, ok := <-in:
				if !ok {
					return
				}
				hidden, err := a.privateFromSession(ctx, id)
				if err != nil || hidden {
					return
				}
				select {
				case out <- ch:
				case <-ctx.Done():
					return
				}
			case <-tick.C:
				hidden, err := a.privateFromSession(ctx, id)
				if err != nil || hidden {
					return
				}
				now, _, err := a.c.current(ctx, a.c.Store.DB, id)
				if err != nil || now == sid {
					continue
				}
				stop() // the old session's stream ends; its chunks are dropped
				for range in {
				}
				if ctx.Err() != nil {
					return
				}
				hidden, err = a.privateFromSession(ctx, id)
				if err != nil || hidden {
					return
				}
				sctx, stop = context.WithCancel(ctx)
				next, err := a.c.Runner.Terminal(sctx, now, "", 0)
				if err != nil {
					return
				}
				in = next
				sid = now
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// workspaceDir is the directory of the thread's workspace, as stored with
// the thread. It is never computed from the thread's ids: a thread made
// before thread numbers keeps the directory it had.
func (c *Core) workspaceDir(ctx context.Context, id control.ThreadID) (string, error) {
	var dir string
	err := c.Store.DB.QueryRowContext(ctx, `SELECT workspace FROM threads WHERE id = ?`, int64(id)).Scan(&dir)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("core: thread %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("core: thread %d: %w", id, err)
	}
	if dir == "" {
		return "", fmt.Errorf("core: thread %d has no workspace yet", id)
	}
	return dir, nil
}

// WorkspaceDir is the directory of the thread's workspace, as stored with
// the thread; an error when it has none yet.
func (c *Core) WorkspaceDir(ctx context.Context, id control.ThreadID) (string, error) {
	if err := c.requireLocalWorkspace(ctx, id); err != nil {
		return "", err
	}
	return c.workspaceDir(ctx, id)
}

func (c *Core) requireLocalWorkspace(ctx context.Context, id control.ThreadID) error {
	var machine string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT machine FROM threads WHERE id=?`, int64(id)).Scan(&machine); err != nil {
		return err
	}
	if machine != store.LocalMachine {
		return fmt.Errorf("core: this operation requires a local workspace; thread %v belongs to worker %s", id, machine)
	}
	return nil
}

// started returns the thread a Start key created, if it was used before.
// A key accepted before thread numbers holds the thread's scope and key.
func (c *Core) started(ctx context.Context, inboxKey string) (control.ThreadID, bool, error) {
	var data []byte
	err := c.Store.DB.QueryRowContext(ctx, `SELECT data FROM inbox WHERE key = ?`, inboxKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("core: inbox: %w", err)
	}
	var id control.ThreadID
	if json.Unmarshal(data, &id) == nil {
		return id, true, nil
	}
	var old struct{ Scope, Key string }
	if err := json.Unmarshal(data, &old); err != nil {
		return 0, false, fmt.Errorf("core: inbox: %w", err)
	}
	err = c.Store.DB.QueryRowContext(ctx, `SELECT id FROM threads WHERE scope = ? AND key = ? ORDER BY id LIMIT 1`, old.Scope, old.Key).Scan(&id)
	if err != nil {
		return 0, false, fmt.Errorf("core: inbox: the thread of %q: %w", inboxKey, err)
	}
	return id, true, nil
}

// current returns the thread's current session and its state.
func (c *Core) current(ctx context.Context, q querier, id control.ThreadID) (int64, control.State, error) {
	var (
		sid   int64
		state string
	)
	err := q.QueryRowContext(ctx, `
		SELECT s.id, s.state FROM sessions s WHERE s.thread_id = ? ORDER BY s.id DESC LIMIT 1`, int64(id)).Scan(&sid, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", fmt.Errorf("core: thread %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return 0, "", fmt.Errorf("core: thread %d: %w", id, readFailed(err))
	}
	return sid, control.State(state), nil
}

func (a *api) Send(ctx context.Context, id control.ThreadID, key string, in control.Input, busy control.Busy) error {
	return a.send(ctx, id, key, in, busy, nil)
}

// sendGuard is an approved interrupt's send: only while turn of session
// runs. What the interrupt did is set before the input is handed over:
// interrupted when it was sent, ended when that turn ended after the input
// was taken and before the interrupt, so that nothing was interrupted
// (#493). repeated is set when the send's key was taken already, by an
// earlier answer that took the input and recorded no outcome: nothing is
// taken or interrupted then, and the caller decides again (#523).
type sendGuard struct {
	approval                     control.RequestID // only the approval answer can mint its private receipt
	deferred                     int64
	session, turn                int64
	interrupted, ended, repeated bool
	// proposal makes it an approved proposal's send instead (#650): a
	// closed thread is ErrClosed, as for any send, and with question, the
	// handle of the question it was proposed to answer, it is sent only
	// while the thread waits on that question, else errGuardEnded.
	proposal bool
	held     bool // durable absence replay: bind the original session/run atomically
	run      string
	question string
}

// interruptsTurn says the send is an approved interrupt of the turn the
// guard names. It never answers an open question: the approver approved an
// interrupt, so the turn is interrupted and the reason is given as the
// approval's marked input, also while a non-blocking question is open (#1995).
func (g *sendGuard) interruptsTurn() bool {
	return g != nil && !g.proposal && g.deferred == 0
}

func sendInboxKey(scope, key string, guard *sendGuard) string {
	if guard != nil && guard.approval != "" {
		return store.ApprovalInputPrefix + string(guard.approval)
	}
	return "send:" + scope + "\x00" + key
}

var errGuardEnded = errors.New("the requested turn ended")

var errPromptBuild = errors.New("ordinary input still needs prompt-build hooks")
var errAttachments = errors.New("input still needs attachment copies")

func (a *api) send(ctx context.Context, id control.ThreadID, key string, in control.Input, busy control.Busy, guard *sendGuard) error {
	if len(in.ScopeFiles) != 0 {
		return ErrForbidden
	}
	scope, err := a.actThreadGrant(ctx, control.OpSend, "Send", id)
	if err != nil {
		return err
	}
	if err := a.left("Send", scope); err != nil {
		return err
	}
	if err := a.proposalKey("Send", scope, key); err != nil {
		return err
	}
	if err := a.ordinaryOnly(ctx, "Send", scope, id); err != nil {
		return err
	}
	if key != "" || a.switchReplay != 0 {
		// One Send of a key at a time, so that the key's check below and the
		// transaction that takes it see the same.
		defer a.c.locks.lock("send:" + scope + "\x00" + key)()
	}
	propose, err := a.outsideProposal(ctx)
	if err != nil {
		return err
	}
	if propose {
		if a.switchReplay != 0 {
			return ErrForbidden
		}
		// A mark changes authorization for new calls, not the identity of an
		// input already accepted under this scope's safe-to-repeat key.
		if key != "" || a.switchReplay != 0 {
			var accepted bool
			if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inbox WHERE key = ?)`, a.sendReceiptKey(scope, key, guard)).Scan(&accepted); err != nil {
				return err
			}
			if accepted {
				if guard != nil {
					guard.repeated = true
				}
				return nil
			}
		}

		// Nothing is sent: a person decides (Caller.Propose).
		if err := a.subscriptionThread(ctx, "Send", scope, id); err != nil {
			return err
		}
		return a.proposeSend(ctx, scope, id, key, in)
	}
	if a.switchReplay == 0 && guard == nil && !a.fresh {
		var held bool
		err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
			var err error
			held, err = a.holdSwitchSendTx(ctx, tx, id, key, in)
			return err
		})
		if err != nil || held {
			return err
		}
	}
	if a.switchReplay != 0 {
		// Keep the switch queue's private receipt and row across an outage;
		// moving it into the old machine queue would reuse its admission key.
		if err := a.c.requireCheckedMachine(ctx, id); err != nil {
			return err
		}
	} else {
		if held, err := a.hold(ctx, id, "send", key, "", heldAction{Input: in, Busy: busy}); err != nil || held {
			return err
		}
	}
	if err := a.subscriptionThread(ctx, "Send", scope, id); err != nil {
		return err
	}
	asked := busy
	if a.caller.RefuseBusy {
		busy = control.Refuse
	}
	// An answer to an open question is not marked: the agent's question
	// tool takes it as the answer, line by line or as a choice's label.
	given := in
	in = a.marked(in)
	var needsBuild bool
	var filesSession int64
	if in, needsBuild, err = a.sendHooks(ctx, id, scope, key, in, guard); err != nil {
		return err
	}
	var (
		sid         int64
		pending     int64
		accepted    bool
		switchHeld  bool
		interrupt   bool
		waits       bool       // it waits for a place (GiveWaiting)
		running     int64      // the turn it waits for the end of, when it interrupts
		answer      string     // the agent's id of the open question this input answers
		wake        bool       // the session is asleep: its agent starts again
		first       FirstInput // a woken session's input
		selected    *FreshSelection
		replacement *Launch
		begin       *Launch       // the first launch of a conversation whose agent never started
		hand        control.Input // what a running session's agent is given
	)
	// The state is read in the write transaction, so it cannot change
	// between the Busy decision and the input.
	take := func(tx *store.Tx) error {
		accepted, interrupt, waits, wake = false, false, false, false
		switchHeld = false
		pending, running, answer, begin = 0, 0, "", nil
		selected, replacement = nil, nil
		var state control.State
		var err error
		sid, state, err = a.c.current(ctx, tx, id)
		if filesSession != 0 && sid != filesSession {
			return fmt.Errorf("core: session changed while fetching attachments; retry the input")
		}
		if err != nil {
			return err
		}
		if (guard == nil || guard.proposal || guard.deferred != 0) && (state == control.Closed || state == control.Removed) {
			// Nothing is accepted: a message does not wake a closed thread.
			return fmt.Errorf("core: send to %v: %w", id, ErrClosed)
		}
		if guard != nil && guard.deferred != 0 {
			if a.c.Deferred == nil || a.deferredID != guard.deferred {
				return ErrForbidden
			}
			if err := a.c.Deferred.guardTx(ctx, tx, guard.deferred, id); err != nil {
				return err
			}
		}
		if in.Link, err = a.c.ownLink(ctx, tx, id, in.Link, a.caller.From); err != nil {
			return err
		}
		if key != "" || a.switchReplay != 0 {
			data, _ := json.Marshal(map[string]any{"thread": id, "session": sid, "text": in.Text})
			ok, err := tx.Accept(ctx, a.sendReceiptKey(scope, key, guard), data)
			if err == nil && !ok && guard != nil {
				guard.repeated = true
			}
			if err != nil || !ok {
				return err // a repeated key is ignored, whatever Busy says
			}
		}
		// Accepted keys keep their original identity even if the caller
		// became marked after the policy read. New-key acceptance above is
		// provisional: this check rolls it back before any input is stored.
		if err := a.outsideCheck(ctx, tx); err != nil {
			return err
		}

		if guard != nil && guard.held {
			var run string
			if err := tx.QueryRowContext(ctx, `SELECT run FROM session_machine_runs WHERE session_id=?`, sid).Scan(&run); err != nil {
				return err
			}
			if sid != guard.session || run != guard.run {
				return errGuardEnded
			}
		}
		if guard != nil && guard.proposal && guard.question != "" {
			// A proposed answer answers the question it was proposed for, or
			// nothing.
			var open string
			err := tx.QueryRowContext(ctx, `SELECT handle FROM requests WHERE session_id = ? AND state = 'open' ORDER BY id DESC LIMIT 1`, sid).Scan(&open)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if !questionOpen(state) || open != guard.question {
				return errGuardEnded
			}
		}
		if guard != nil && !guard.proposal && guard.deferred == 0 {
			var turn int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL ORDER BY id DESC LIMIT 1`, sid).Scan(&turn)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if errors.Is(err, sql.ErrNoRows) || sid != guard.session || state != control.Running || turn != guard.turn {
				return errGuardEnded
			}
		}
		// The input answers the open question; a non-blocking one is open
		// while the thread runs or is idle too (#1111). An answer never
		// waits; into a running turn it goes only as busy allows, and it
		// interrupts nothing. An approved interrupt answers nothing (#1995).
		var question string
		if questionOpen(state) && !a.caller.AnswersNoQuestion() && !guard.interruptsTurn() {
			err := tx.QueryRowContext(ctx, `SELECT request FROM requests WHERE session_id = ? AND state = 'open' ORDER BY id DESC LIMIT 1`, sid).Scan(&question)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("core: request: %w", err)
			}
		}
		if a.switchReplay != 0 {
			if err := a.c.switchInputLink(ctx, tx, id, scope, given.Link, a.switchReplay); err != nil {
				return err
			}
			var first string
			if err := tx.QueryRowContext(ctx, `SELECT first_input FROM sessions WHERE id=?`, sid).Scan(&first); err != nil {
				return err
			}
			if first != "" {
				return ErrBusy
			}
			var pending bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id=?)`, int64(id)).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return ErrBusy
			}
		}
		if a.switchReplay == 0 && guard == nil && question == "" && !a.fresh {
			switchHeld, err = a.holdSwitchInputTx(ctx, tx, id, key, given)
			if err != nil || switchHeld {
				accepted = switchHeld
				return err
			}
		}
		if state == control.Running {
			switch busy {
			case control.Refuse:
				if asked != control.Refuse {
					a.c.Log.Warn("control call refused", "op", "Send", "principal", string(a.caller.Principal), "scope", scope,
						"reason", "the caller may not deliver into or interrupt a turn")
				}
				return fmt.Errorf("core: send to %v: %w", id, ErrBusy)
			case control.Interrupt:
				interrupt = question == ""
			}
		}
		if a.fresh && state != control.Asleep {
			// A wake's conversation that a non-blocking question of its own
			// kept awake when its turn ended (#1111) takes the next input of
			// its kind, which only a new turn can withdraw it with (#2031).
			var aside sql.NullString
			if state == control.Idle {
				if err := tx.QueryRowContext(ctx, `SELECT set_aside FROM sessions WHERE id = ?`, sid).Scan(&aside); err != nil {
					return fmt.Errorf("core: send to %v: %w", id, err)
				}
			}
			if !aside.Valid {
				// The key is not taken: the transaction is rolled back.
				return fmt.Errorf("core: send to %v: %s: %w", id, state, ErrAwake)
			}
		}
		if !a.fresh && question == "" && (guard == nil || guard.held || guard.deferred != 0) && (state == control.Creating || state == control.Idle || state == control.Running) {
			// A conversation of one input's own runs (AsFresh): this input is
			// for the conversation it set aside, which the session resumes once
			// that one ended. It is refused, not delivered into it; the chat
			// front end tries again, and an answer to a question of it is taken.
			var aside sql.NullString
			if err := tx.QueryRowContext(ctx, `SELECT set_aside FROM sessions WHERE id = ?`, sid).Scan(&aside); err != nil {
				return fmt.Errorf("core: send to %v: %w", id, err)
			}
			if aside.Valid {
				a.c.held.refused(id)
				return fmt.Errorf("core: send to %v: %w: %w", id, control.ErrWakeRunning, ErrBusy)
			}
		}
		if needsBuild && question == "" {
			// Roll back the key and run the missing point outside the write
			// transaction before accepting this as ordinary input.
			return errPromptBuild
		}
		if len(in.Attachments) > 0 {
			if state != control.Idle && state != control.Running && state != control.Waiting && state != control.Asleep {
				return fmt.Errorf("core: send to %v: %w", id, session.ErrRefused)
			}
			if state == control.Waiting && a.caller.AnswersNoQuestion() {
				return fmt.Errorf("core: send to %v: %w: %w", id, control.ErrWaitingOnQuestion, ErrBusy)
			}
			return errAttachments
		}
		if a.fresh && a.caller.NoAnswer && state == control.Asleep && a.c.SelectFresh != nil {
			var confined bool
			if err := tx.QueryRowContext(ctx, `SELECT confined FROM threads WHERE id=?`, int64(id)).Scan(&confined); err != nil {
				return err
			}
			if confined {
				selected, err = a.c.SelectFresh(ctx, tx, id, sid, key)
				if err != nil {
					return err
				}
			}
		}
		if !a.fresh {
			if _, err := inputMark(ctx, tx, id, sid, in.Outside); err != nil {
				return err
			}
		}
		if guard == nil && question == "" {
			// Kept for the supervisor's next wake while its usage limit
			// stops it, with its files: nothing more is accepted. A guarded
			// send never reaches a supervisor's thread: proposals and
			// deferred inputs are OrdinaryOnly, and a machine's held actions
			// are for remote runs, while confined threads stay local.
			// An answer to the thread's open question is delivered as one,
			// as Answer delivers it: kept, it would leave the question open
			// and the thread waiting, and no wake reaches a waiting thread.
			var stopPos uint64
			if selected != nil {
				stopPos = selected.StopPos
			}
			if held, err := a.c.limitHeldTx(ctx, tx, scope, id, a.caller, in, stopPos); err != nil || held {
				if held {
					a.c.Log.Info("a message to the supervisor kept for its next wake: its agent's usage limit stops it", "scope", scope, "thread", int64(id))
				}
				return err
			}
		}
		marked := FirstInput{Webhook: a.caller.Webhook, Principal: a.caller.Principal, From: a.caller.From, Key: key, Text: in.Text, Link: in.Link,
			Before: in.Before, After: in.After, Via: a.caller.Via, Files: in.Files, Outside: in.Outside}
		if question == "" && (guard == nil || guard.held || guard.deferred != 0) {
			if waits, err = a.c.mustWait(ctx, tx, scope, id, state); err != nil {
				return err
			}
			if waits && a.fresh {
				// The key is not taken: the transaction is rolled back.
				return fmt.Errorf("core: send to %v: no place is free: %w", id, ErrBusy)
			}
		}
		if err := a.home(ctx, tx, id, scope); err != nil {
			return err
		}
		accepted = true
		if waits {
			if interrupt {
				if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&running); err != nil {
					return fmt.Errorf("core: send to %v: %w", id, err)
				}
			}
			return keep(ctx, tx, id, marked, a.caller.NoAnswer)
		}
		if state == control.Asleep && !a.fresh {
			// A conversation started while its supervisor's usage limit
			// stopped it has no agent to resume: this input starts it.
			var (
				kind                          control.ThreadKind
				begun                         bool
				started, agent, model, effort string
			)
			if err := tx.QueryRowContext(ctx, `SELECT t.kind, s.spec != '', s.first_input, s.agent, s.model, s.effort FROM sessions s JOIN threads t ON t.id = s.thread_id WHERE s.id = ?`,
				sid).Scan(&kind, &begun, &started, &agent, &model, &effort); err != nil {
				return fmt.Errorf("core: send to %v: %w", id, err)
			}
			if kind == control.KindConversation && !begun {
				marked.AcceptedOperation = control.OpSend
				l, err := a.c.firstLaunchTx(ctx, tx, id, sid, started, agent, model, effort, marked)
				begin = &l
				return err
			}
		}
		if state == control.Asleep {
			if selected != nil {
				replacement, err = a.c.selectFreshTx(ctx, tx, id, sid, marked, selected)
				if err != nil {
					return err
				}
				if replacement != nil {
					sid = replacement.Session
					if key != "" || a.switchReplay != 0 {
						_, err = tx.ExecContext(ctx, `UPDATE inbox SET data=json_set(data,'$.session',?) WHERE key=?`, sid, a.sendReceiptKey(scope, key, guard))
					}
					return err
				}
			}
			wake = true
			first, err = a.c.wakeTx(ctx, tx, id, sid, marked, a.fresh)
			return err
		}
		if state == control.Waiting && a.caller.AnswersNoQuestion() {
			// The key is not taken: the transaction is rolled back.
			return fmt.Errorf("core: send to %v: waiting on a question: %w: %w", id, control.ErrWaitingOnQuestion, ErrBusy)
		}
		if question != "" {
			answer = question
			pending, err = a.c.pendQuestionAnswer(ctx, tx, sid, session.Input{Kind: session.Answer, Principal: a.caller.Principal, From: a.caller.From,
				Key: key, Text: given.Text, Request: question, Link: in.Link, Via: a.caller.Via, Files: in.Files},
				session.PendingAnswer{Answer: control.Answer{Text: given.Text + control.FileLines(given.Files)}, Files: in.Files})
			if err == nil {
				err = a.c.keepPendingAuthority(ctx, tx, pending, a.caller, control.OpSend)
			}
			return err
		}
		pending, hand, err = a.c.sendTx(ctx, tx, sid, marked)
		if err == nil {
			err = a.c.keepPendingAuthority(ctx, tx, pending, a.caller, control.OpSend)
		}
		return err
	}
	// Copies resolved for this input are removed when the transaction that
	// would take it rolled back. A committed one may have stored it (or kept
	// it for a supervisor's wake): they are kept. A failed commit response is
	// no proof that nothing was stored: they are kept unless the input's key
	// shows that it was not accepted.
	var copiesDone func(bool)
	rolledBack, committing, commitFailed := false, false, false
	defer func() {
		if copiesDone == nil {
			return
		}
		keep := !rolledBack
		if commitFailed {
			check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			var exists bool
			qerr := a.c.Store.DB.QueryRowContext(check, `SELECT EXISTS(SELECT 1 FROM inbox WHERE key = ?)`, a.sendReceiptKey(scope, key, guard)).Scan(&exists)
			cancel()
			keep = key == "" && a.switchReplay == 0 || qerr != nil || exists
		}
		copiesDone(keep)
	}()
	for {
		committing = false
		err = a.c.Store.Update(ctx, func(tx *store.Tx) (fail error) {
			defer func() { rolledBack, committing = fail != nil, fail == nil }()
			if err := take(tx); err != nil {
				return err
			}
			if accepted {
				if guard != nil && guard.deferred != 0 {
					if waits {
						return ErrBusy
					}
					if err := a.c.Deferred.acceptedTx(ctx, tx, guard.deferred, sid, pending, wake); err != nil {
						return err
					}
				}
				return a.acceptHeld(ctx, tx, pending)
			}
			return nil
		})
		commitFailed = committing && err != nil
		if errors.Is(err, errAttachments) {
			filesSession = sid
			if in, err = a.c.resolveAttachments(ctx, sid, a.caller.From, key, in, &copiesDone); err != nil {
				return err
			}
			given.Files = in.Files
			continue
		}
		if !errors.Is(err, errPromptBuild) {
			break
		}
		needsBuild = false
		if in, err = a.runInputHooks(ctx, "Send", id, scope, in, PointBeforePromptBuild); err != nil {
			return err
		}
	}
	if errors.Is(err, errOutsideChanged) {
		if a.switchReplay != 0 {
			return ErrForbidden
		}
		return a.proposeSend(ctx, scope, id, key, given)
	}
	if err != nil || !accepted {
		return err
	}
	if switchHeld {
		return nil
	}
	if !a.fresh && (guard == nil || guard.held || guard.deferred != 0) {
		a.c.held.taken(id)
	}
	if waits {
		a.c.places.tell()
	}
	if answer != "" {
		return a.c.Runner.Answer(ctx, sid, pending, answer, control.Answer{Text: given.Text + control.FileLines(given.Files)})
	}
	if replacement != nil {
		return a.c.launch(ctx, *replacement, "")
	}
	if begin != nil {
		if err := a.c.launch(ctx, *begin, ""); err != nil {
			return fmt.Errorf("core: send to %v: %w", id, err)
		}
		return nil
	}
	if wake {
		if err := a.c.resume(ctx, sid, first); err != nil {
			return fmt.Errorf("core: send to %v: %w", id, err)
		}
		return nil
	}
	var notInterrupted error
	if interrupt {
		// A guarded send names its turn: the runner interrupts only while
		// that turn runs, checked in the step that interrupts (#457), so a
		// turn that ended since the input was taken, and the turn after
		// it, are not interrupted (#493). The input was taken while that
		// turn ran, and is handed over as any input of a turn that ended
		// first: it starts the next one, or joins one that started.
		// An input that waits names it too: it may be given before the
		// interrupt, and it is not its own turn that is interrupted.
		turn := running
		if guard != nil {
			turn = guard.turn
		}
		err := a.c.Runner.Interrupt(ctx, sid, turn, session.Stopper{})
		switch {
		case waits && errors.Is(err, session.ErrRefused): // the turn ended
		case guard != nil && errors.Is(err, session.ErrRefused):
			guard.ended = true
		case errors.Is(err, control.ErrNotInterrupted):
			// The input was taken: it waits for the end of the turn.
			notInterrupted = fmt.Errorf("core: send to %v: the input was taken and waits for the end of the turn; the interrupt: %w", id, err)
		case err != nil:
			return fmt.Errorf("core: send to %v: interrupt: %w", id, err)
		case guard != nil:
			guard.interrupted = true
		}
	}
	if waits {
		return notInterrupted
	}
	return errors.Join(notInterrupted, a.c.Runner.Deliver(ctx, sid, pending, hand))
}

// wakeTx wakes session sid of thread id with in, in tx, and returns what
// resume is given once tx is committed. fresh sets its conversation aside
// for in's own (AsFresh).
func (c *Core) wakeTx(ctx context.Context, tx *store.Tx, id control.ThreadID, sid int64, in FirstInput, fresh bool) (FirstInput, error) {
	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pending_placements WHERE thread_id=?`, int64(id)).Scan(&pending); err != nil {
		return in, err
	}
	if pending > 0 {
		return in, fmt.Errorf("core: thread waits for placement: %w", ErrBusy)
	}
	in.Wake = true
	in.AcceptedOperation = control.OpSend
	if in.NoInput {
		in.AcceptedOperation = control.OpAttach
	}
	if err := c.Machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.Wake}); err != nil {
		return in, err
	}
	if fresh {
		in.ConversationKey = in.Key
		// The conversation is set aside for this input's own.
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET set_aside = agent_session_id, outside_key = ? WHERE id = ? AND set_aside IS NULL`, in.Key, sid); err != nil {
			return in, fmt.Errorf("core: wake: %w", err)
		}
	} else {
		if c.Preface != nil {
			var err error
			if in.Context, err = c.Preface(ctx, tx, id); err != nil {
				return in, fmt.Errorf("core: wake: %w", err)
			}
		}
		earlier, err := owedAtWake(ctx, tx, sid)
		if err != nil {
			return in, err
		}
		in.Context = earlier + in.Context
	}
	if c.TurnContext != nil && !fresh {
		context, err := c.TurnContext(ctx, tx, sid)
		if err != nil {
			return in, err
		}
		in.Context += context
	}
	line, err := inputMark(ctx, tx, id, sid, in.Outside)
	if err != nil {
		return in, err
	}
	in.Context = line + in.Context
	fi, _ := json.Marshal(in)
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET first_input = ?, launch = 1 WHERE id = ?`, string(fi), sid); err != nil {
		return in, fmt.Errorf("core: wake: %w", err)
	}
	return in, nil
}

// sendTx gives session sid the input in, in tx, and returns what Deliver is
// given once tx is committed.
func (c *Core) sendTx(ctx context.Context, tx *store.Tx, sid int64, in FirstInput) (pending int64, hand control.Input, err error) {
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM sessions WHERE id = ?`, sid).Scan(&state); err != nil {
		return 0, hand, err
	}
	if err := c.Machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.Send, Principal: in.Principal, From: in.From, Key: in.Key,
		Text: in.Text, Link: in.Link, Before: in.Before, After: in.After, Via: in.Via, Files: in.Files}); err != nil {
		return 0, hand, err
	}
	earlier, err := owed(ctx, tx, sid)
	if err != nil {
		return 0, hand, err
	}
	var newContext string
	if c.TurnContext != nil {
		context, err := c.TurnContext(ctx, tx, sid)
		if err != nil {
			return 0, hand, err
		}

		newContext = context
		earlier += context
	}
	var thread control.ThreadID
	if err := tx.QueryRowContext(ctx, `SELECT thread_id FROM sessions WHERE id = ?`, sid).Scan(&thread); err != nil {
		return 0, hand, err
	}
	line, err := inputMark(ctx, tx, thread, sid, in.Outside)
	if err != nil {
		return 0, hand, err
	}
	earlier = line + earlier
	hand = forAgent(in.Input())
	origin := &session.InputOrigin{Principal: in.Principal, From: in.From, Key: in.Key, Via: in.Via, Text: in.Text}
	if control.State(state) == control.Idle {
		if err := tx.QueryRowContext(ctx, `SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&origin.Turn); err != nil {
			return 0, hand, err
		}
	}
	pending, err = pend(ctx, tx, sid, "", session.PendingInput{Input: hand, Origin: origin, Files: in.Files, NewContext: newContext}, earlier)
	if err == nil {
		err = c.keepPendingAuthority(ctx, tx, pending, control.Caller{Webhook: in.Webhook, Principal: in.Principal, From: in.From, Via: in.Via}, control.OpSend)
	}
	hand.Text = earlier + hand.Text
	return pending, hand, err
}

// forAgent is in as the agent gets it: the text the plugins added is in
// its Text.
func forAgent(in control.Input) control.Input {
	in.Text, in.Before, in.After = in.ForAgent(), "", ""
	return in
}

// sendHooks runs the input hook points for in, a Send of key to thread id
// in scope (inputHooks), unless the key was accepted before: the Send then
// takes nothing, and a hook runs once for one accepted input, also when the
// input is given again after a restart. No hook runs for a thread that is
// closed, removed or failed: its Send is refused here, and not left to the
// transaction, which would take the input without its hooks should the
// thread be reopened or started again in between. Only a Send that guard
// ties to the running turn is left to it in a closed, removed or failed thread:
// that turn is over.
// The boolean says prompt-build is still owed if this becomes ordinary
// input. The caller holds the key's lock.
func (a *api) sendHooks(ctx context.Context, id control.ThreadID, scope, key string, in control.Input, guard *sendGuard) (control.Input, bool, error) {
	in.Before, in.After = "", ""
	if a.c.Hooks == nil {
		return in, false, nil
	}
	if key != "" || a.switchReplay != 0 {
		var n int
		if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE key = ?`, a.sendReceiptKey(scope, key, guard)).Scan(&n); err != nil {
			return in, false, fmt.Errorf("core: send key: %w", readFailed(err))
		}
		if n > 0 {
			if a.c.stateRead != nil {
				a.c.stateRead()
			}
			return in, false, nil
		}
	}
	sid, state, err := a.c.current(ctx, a.c.Store.DB, id)
	if a.c.stateRead != nil {
		a.c.stateRead()
	}
	guardedFailure := state == control.Failed && guard != nil && !guard.proposal && guard.deferred == 0
	if err == nil && (state == control.Closed || state == control.Removed || guardedFailure) {
		if guard != nil && !guard.proposal && guard.deferred == 0 {
			return in, false, nil
		}
		return in, false, fmt.Errorf("core: send to %v: %w", id, ErrClosed)
	}
	if err == nil && state == control.Failed {
		return in, false, fmt.Errorf("core: send to %v: the thread is failed: %w", id, session.ErrRefused)
	}
	if err == nil && questionOpen(state) && !a.caller.AnswersNoQuestion() && !guard.interruptsTurn() {
		var open int
		if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM requests WHERE session_id = ? AND state = 'open'`, sid).Scan(&open); err != nil {
			return in, false, fmt.Errorf("core: request: %w", readFailed(err))
		}
		if open > 0 {
			// It is the answer to the open question, which reaches the agent as
			// given: only the gate runs. If it becomes ordinary input, the
			// transaction requests the missing prompt-build point.
			in, err := a.runInputHooks(ctx, "Send", id, scope, in, PointBeforeAgentRun)
			return in, true, err
		}
	}
	in, err = a.inputHooks(ctx, "Send", id, scope, in)
	return in, false, err
}

func (a *api) Answer(ctx context.Context, req control.RequestID, ans control.Answer) error {
	return a.answer(ctx, req, ans, false, 0)
}

// AnswerInput retains Send's input gate while naming the original question.
// Buttons and wire Answer keep their existing Answer behavior.
func (a *api) AnswerInput(ctx context.Context, req control.RequestID, position int64, in control.Input) error {
	return a.answer(ctx, req, control.Answer{Text: in.Text, Link: in.Link}, true, position)
}

func (a *api) answer(ctx context.Context, req control.RequestID, ans control.Answer, input bool, position int64) error {
	if input {
		defer a.c.locks.lock("question-input:" + string(req))()
	}
	if a.caller.Limit != nil && !slices.Contains(a.caller.Limit.Operations, "Answer") {
		// The request's scope is read for the log line only: the caller is
		// refused alike whether the request exists or not.
		return a.granted("Answer", a.c.requestScope(ctx, req))
	}
	if err := a.check(control.OpAnswer, "Answer", ""); err != nil {
		return err
	}
	var (
		scope    string
		thread   control.ThreadID
		sid      int64
		agentReq string
		state    string
		approval bool
		opening  int64
	)
	err := a.c.Store.DB.QueryRowContext(ctx, `
		SELECT t.scope, t.id, r.session_id, r.request, r.state, r.approval, CASE WHEN ? THEN coalesce((SELECT max(e.pos) FROM events e WHERE e.thread_id=t.id AND e.kind='request' AND json_extract(e.data,'$.request')=r.handle),0) ELSE 0 END FROM requests r
		JOIN sessions s ON s.id = r.session_id JOIN threads t ON t.id = s.thread_id
		WHERE r.handle = ?`, input, string(req)).Scan(&scope, &thread, &sid, &agentReq, &state, &approval, &opening)
	if errors.Is(err, sql.ErrNoRows) {
		if input {
			return noRequestErr(req)
		}
		return a.answerApproval(ctx, req, ans)
	}
	if err != nil {
		a.c.Log.Warn("control call refused", "op", "Answer", "principal", string(a.caller.Principal), "request", string(req), "reason", err)
		return fmt.Errorf("core: answer %q: %w", req, err)
	}
	if !slices.Contains(a.caller.Scopes, scope) {
		a.hidden("Answer", "request", string(req), scope)
		return noRequestErr(req)
	}
	if err := a.act(ctx, control.OpAnswer, "Answer", scope); err != nil {
		return err
	}
	if err := a.ordinaryOnly(ctx, "Answer", scope, thread); err != nil {
		return err
	}
	if state != session.RequestOpen {
		return fmt.Errorf("core: answer %q: the request is %s: %w", req, state, ErrNotOpen)
	}
	if input && (approval || position <= 0 || opening != position) {
		return fmt.Errorf("core: typed reply needs an ordinary question: %w", ErrNotOpen)
	}
	answerKey := string(req)
	if input {
		answerKey += ":question:" + fmt.Sprint(position)
	}
	if input {
		// A durable receipt means this reply was admitted already, even while
		// unavailable. Return its existing outcome without running the gate again.
		if a.c.Away != nil && !a.heldReplay {
			var n int
			if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM machine_held_actions WHERE thread_id=? AND kind='answer' AND key=?`, int64(thread), answerKey).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				_, err := a.hold(ctx, thread, "answer", answerKey, string(req), heldAction{Answer: ans, QuestionInput: input, QuestionPosition: position})
				return err
			}
		}
		// A held answer has already passed this gate. Recovery retains its
		// opening position and skips the accepted input hook.
		if !a.heldReplay {
			if _, err := a.runInputHooks(ctx, "AnswerInput", thread, scope, control.Input{Text: ans.Text, Link: ans.Link}, PointBeforeAgentRun); err != nil {
				return err
			}
		}
	}
	if held, err := a.hold(ctx, thread, "answer", answerKey, string(req), heldAction{Answer: ans, QuestionInput: input, QuestionPosition: position}); err != nil || held {
		return err
	}
	if err := a.subscriptionThread(ctx, "Answer", scope, thread); err != nil {
		return err
	}

	// The machine refuses it, atomically, if it was closed since.
	var pending int64
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		if input {
			if err := ordinaryQuestionTx(ctx, tx, req, sid, position); err != nil {
				return err
			}
		}
		var err error
		if ans.Link, err = a.c.ownLink(ctx, tx, thread, ans.Link, a.caller.From); err != nil {
			return err
		}
		var value any = ans
		if input {
			value = struct {
				control.Answer
				QuestionPosition int64 `json:"question_position"`
			}{ans, position}
		}
		pending, err = a.c.pendQuestionAnswer(ctx, tx, sid, session.Input{Kind: session.Answer, Principal: a.caller.Principal, From: a.caller.From,
			Key: "answer:" + answerKey, Text: ans.Text, Request: agentReq, Link: ans.Link, Via: a.caller.Via}, value)
		if err == nil {
			err = a.c.keepPendingAuthority(ctx, tx, pending, a.caller, control.OpAnswer)
			if err == nil {
				err = a.acceptHeld(ctx, tx, pending)
			}
		}
		return err
	})
	if err != nil {
		if errors.Is(err, session.ErrRefused) {
			return fmt.Errorf("core: answer %q: %w: %w", req, ErrNotOpen, err)
		}
		return err
	}
	return a.c.Runner.Answer(ctx, sid, pending, agentReq, ans)
}

// Stop interrupts the thread's running turn; with turn not 0, only while
// that turn is the running one. The runner checks the turn in the step that
// sends the interrupt, so a turn that ended after the caller looked, and
// the turn after it, are never stopped by the call.
func (a *api) Stop(ctx context.Context, id control.ThreadID, turn int64) error {
	scope, err := a.actThreadGrant(ctx, control.OpStop, "Stop", id)
	if err != nil {
		return err
	}
	sid, state, err := a.c.current(ctx, a.c.Store.DB, id)
	if err != nil {
		return err
	}
	if state != control.Running {
		if err := a.subscriptionThread(ctx, "Stop", scope, id); err != nil {
			return err
		}
		if turn != 0 {
			return fmt.Errorf("core: stop turn %d of thread %d: it is not running: %w", turn, id, session.ErrRefused)
		}
		return nil
	}
	request := ""
	if turn != 0 {
		request = fmt.Sprint(turn)
	}
	if held, err := a.hold(ctx, id, "stop", "", request, heldAction{}); err != nil || held {
		if err != nil {
			return err
		}
		return ErrActionHeld
	}
	if err := a.subscriptionThread(ctx, "Stop", scope, id); err != nil {
		return err
	}
	// Who asked goes on the turn the runner interrupts, chosen in the same
	// step, so that the reader of that turn's end can tell it was stopped.
	return a.c.Runner.Interrupt(ctx, sid, turn, session.Stopper{Principal: a.caller.Principal, From: a.caller.From, Via: a.caller.Via})
}

// mayRead reports whether the caller may see e: its kind, when the caller
// is limited to some kinds, its scope, and every scope its data lists
// under "scopes" (an event about threads in several scopes, such as the
// end of a login outage). A layout event belongs to no scope, and every
// reader gets it.
func (a *api) mayRead(e control.Event) bool {
	if l := a.caller.Limit; l != nil && !slices.Contains(l.Events, e.Kind) {
		return false
	}
	if e.Kind == KindLayout && e.Thread == 0 && e.Scope == "" {
		return true // of no scope, and it names only a client (SetLayout)
	}
	if !slices.Contains(a.caller.Scopes, e.Scope) || !a.personSees(e.Scope) {
		return false
	}
	var d struct {
		Scopes []string `json:"scopes"`
	}
	if len(e.Data) > 0 {
		json.Unmarshal(e.Data, &d) // data that is not an object names no scopes
	}
	for _, s := range d.Scopes {
		if !slices.Contains(a.caller.Scopes, s) || !a.personSees(s) {
			return false
		}
	}
	return true
}

// readable is e as the caller may read it: without its text when the
// caller may not read text.
func (a *api) readable(e control.Event) control.Event {
	if a.caller.NoText {
		return control.WithoutText(e)
	}
	return e
}

func (a *api) Events(ctx context.Context, f control.Filter, after uint64) (<-chan control.Event, error) {
	if _, err := a.filterScope(ctx, "Events", &f); err != nil {
		return nil, err
	}
	in := make(chan control.Event)
	out := make(chan control.Event)
	go func() {
		err := a.c.Store.FollowMark(ctx, f, after, in, func(pos uint64) {
			select {
			case in <- control.Event{Pos: pos, Kind: control.CaughtUp}:
			case <-ctx.Done():
			}
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			a.c.Log.Error("following events", "err", err)
		}
		close(in)
	}()
	go func() {
		defer close(out)
		for e := range in {
			if e.Kind != control.CaughtUp && !a.mayRead(e) {
				continue
			}
			if e.Thread != 0 {
				hidden, err := a.privateFromSession(ctx, e.Thread)
				if err != nil || hidden {
					continue
				}
			}
			e = a.readable(e)
			select {
			case out <- e:
			case <-ctx.Done():
				for range in { // let Follow see ctx and stop
				}
				return
			}
		}
	}()
	return out, nil
}

func (a *api) SignInLink(ctx context.Context, way control.Way) (string, error) {
	if err := a.check(control.OpSignIn, "SignInLink", ""); err != nil {
		return "", err
	}
	person := string(a.caller.Principal)
	if !a.c.MaySignIn(person) {
		return a.memberSignInLink(ctx, way)
	}
	if a.c.Setup != nil {
		if err := a.c.Setup.Authorize(ctx, a.caller); err != nil {
			return "", err
		}
	}
	if a.c.SignIn == nil {
		return "", fmt.Errorf("core: SignInLink: %w", ErrNoDashboard)
	}
	switch way {
	case "", control.WayLocal, control.WayWeb:
	default:
		return "", fmt.Errorf("core: SignInLink: %q is not a listener: say %q or %q", way, control.WayLocal, control.WayWeb)
	}
	if a.c.Setup != nil {
		if ready, ok := a.c.SignIn.(interface {
			NewReadyLink(context.Context, string, control.Way) (string, error)
		}); ok {
			return ready.NewReadyLink(ctx, person, way)
		}
	}
	return a.c.SignIn.NewLink(ctx, person, way)
}

// checkHost allows HostTerminals, HostScreen and HostView: only when they are on, and
// only to the owner's caller with OpHost.
func (a *api) checkHost(name string) error {
	if err := a.granted(name, ""); err != nil {
		return err
	}
	if a.c.HostTerms != nil && a.c.People != nil && a.c.People.Owner() != "" &&
		a.caller.Principal == control.Principal(a.c.People.Owner()) {
		return a.check(control.OpHost, name, "")
	}
	a.c.Log.Warn("control call refused", "op", name, "principal", string(a.caller.Principal))
	return fmt.Errorf("core: %s: %w", name, ErrForbidden)
}

// hostPIDs includes local session hosts and connected attach clients. The
// stored launch is written before the host starts, its PID only afterward.
// Worker process identities belong to another machine and must not be used
// to exclude local terminals. Unknown machine ownership still refuses access.
func (c *Core) hostPIDs(ctx context.Context) ([]int, error) {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT s.id, s.host_pid, t.machine FROM sessions s
		LEFT JOIN threads t ON t.id = s.thread_id
		WHERE (s.host_pid > 0 OR s.spec != '') AND s.state NOT IN (?, ?, ?)`,
		string(control.Asleep), string(control.Closed), string(control.Removed))
	if err != nil {
		return nil, fmt.Errorf("core: %w", err)
	}
	type runningHost struct {
		id  int64
		pid int
	}
	var hosts []runningHost
	for rows.Next() {
		var h runningHost
		var machine string
		if err := rows.Scan(&h.id, &h.pid, &machine); err != nil {
			rows.Close()
			return nil, fmt.Errorf("core: %w", err)
		}
		if machine != store.LocalMachine {
			continue
		}
		hosts = append(hosts, h)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, h := range hosts {
		if h.pid > 0 {
			pids = append(pids, h.pid)
		}
		r, ok := c.Runner.(interface {
			AttachedPIDs(context.Context, int64) ([]int, error)
		})
		if !ok {
			return nil, fmt.Errorf("core: session %d: attached processes cannot be identified", h.id)
		}
		attached, err := r.AttachedPIDs(ctx, h.id)
		if err != nil {
			return nil, err
		}
		pids = append(pids, attached...)
	}
	return pids, nil
}

func (a *api) HostTerminals(ctx context.Context) ([]control.HostTerminal, error) {
	if err := a.checkHost("HostTerminals"); err != nil {
		return nil, err
	}
	owned, err := a.c.hostPIDs(ctx)
	if err != nil {
		return nil, err
	}
	list, err := a.c.HostTerms.List(ctx, owned)
	if err != nil {
		return nil, err
	}
	// A session a person started may be one of a thread's, opened again in
	// their own window (design, section 4.8): the row names that thread.
	for _, t := range list {
		r := t.Reported
		if r == nil {
			continue
		}
		var id int64
		err := a.c.Store.DB.QueryRowContext(ctx, `SELECT thread_id FROM sessions WHERE agent = ? AND agent_session_id = ?
			ORDER BY id DESC LIMIT 1`, r.Agent, r.Session).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("core: HostTerminals: %w", err)
		}
		// Named only to a caller that may read the thread, as Threads
		// would list it; another caller sees the window without it.
		tid := control.ThreadID(id)
		scope, err := a.c.scopeOf(ctx, a.c.Store.DB, tid)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if err == nil && a.caller.May.Has(control.OpRead) && slices.Contains(a.caller.Scopes, scope) && a.personSees(scope) {
			r.Thread = &tid
		}
	}
	return list, nil
}

// HostScreen reads one tmux pane's screen. A caller that may not read
// text (NoText) is refused every pane, before anything runs: a pane can
// show a session's text with none of hataori's processes in it, as after
// `hataori attach` ends.
func (a *api) HostScreen(ctx context.Context, pane string) (string, error) {
	var screen string
	err := a.hostRead(ctx, "HostScreen", pane, func(owned []int) (ok bool, err error) {
		screen, ok, err = a.c.HostTerms.Screen(ctx, pane, owned)
		return ok, err
	})
	if err != nil {
		return "", err
	}
	return screen, nil
}

// HostView reads one tmux pane's screen and its cursor, checked as
// HostScreen is.
func (a *api) HostView(ctx context.Context, pane string) (control.HostView, error) {
	var v control.HostView
	err := a.hostRead(ctx, "HostView", pane, func(owned []int) (ok bool, err error) {
		v, ok, err = a.c.HostTerms.View(ctx, pane, owned)
		return ok, err
	})
	if err != nil {
		return control.HostView{}, err
	}
	return v, nil
}

// hostRead makes the checks of a read of one pane around read, which
// reports ok false for a pane that HostTerminals would not list. A caller
// that may not read text is refused every pane, before any is read.
func (a *api) hostRead(ctx context.Context, name, pane string, read func(owned []int) (bool, error)) error {
	if err := a.checkHost(name); err != nil {
		return err
	}
	if a.caller.NoText {
		return a.refused(name, "", "the caller may not read text")
	}
	owned, err := a.c.hostPIDs(ctx)
	if err != nil {
		return err
	}
	ok, err := read(owned)
	if err == nil && !ok {
		err = fmt.Errorf("core: %s: tmux pane %q: %w", name, pane, ErrNotFound)
	}
	return err
}

// attachTimeout bounds how long AttachTerminal waits for the session host
// of a thread that is being started or woken.
const attachTimeout = 90 * time.Second

// AttachTerminal readies a thread for a person's terminal on the host: the
// owner only, and only with OpAttach. A thread that is closed, removed or
// failed, and an agent known to have no terminal, are refused before
// anything changes. An asleep thread is woken with no input first.
func (a *api) attachmentSession(ctx context.Context, id control.ThreadID, name string, remote bool) (int64, error) {
	scope, err := a.checkThread(ctx, control.OpAttach, name, id)
	if err != nil {
		return 0, err
	}
	if owner := a.c.People.Owner(); owner == "" || a.caller.Principal != control.Principal(owner) {
		return 0, a.refused(name, scope, "only the owner may attach a terminal")
	}
	var machine string
	if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT machine FROM threads WHERE id=?`, int64(id)).Scan(&machine); err != nil {
		return 0, err
	}
	if (machine != store.LocalMachine) != remote {
		return 0, fmt.Errorf("core: %s requires the matching local or worker attachment operation: %w", name, session.ErrRefused)
	}
	// What is typed there starts turns, as a Send would.
	if err := a.left(name, scope); err != nil {
		return 0, err
	}
	var (
		sid    int64
		number = int64(id)
		wake   bool
	)
	checked, _, err := a.c.current(ctx, a.c.Store.DB, id)
	if err != nil {
		return 0, err
	}
	onPipes := a.c.Runner.OnPipes(checked)
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		wake = false
		var (
			state control.State
			err   error
		)
		if sid, state, err = a.c.current(ctx, tx, id); err != nil {
			return err
		}
		switch state {
		case control.Closed, control.Removed:
			return fmt.Errorf("core: attach to thread %d: it is %s: %w: %w", number, state, ErrClosed, session.ErrRefused)
		case control.Failed:
			return fmt.Errorf("core: attach to thread %d: its session failed and has no agent running: %w", number, session.ErrRefused)
		}
		if sid != checked {
			return fmt.Errorf("core: attachment session changed; request it again: %w", session.ErrRefused)
		}
		if onPipes {
			return fmt.Errorf("core: attach to thread %d: %w: %w", number, ErrNoTerminal, session.ErrRefused)
		}
		if state != control.Asleep {
			// The idle period starts again now, in the transaction the idle
			// check also writes in: the session is not put to sleep between
			// this answer and the terminal reaching its host, which then
			// reports it attached.
			at := a.c.now().UnixMilli()
			_, err := tx.ExecContext(ctx, `UPDATE sessions SET updated_at = max(updated_at, ?),
				attach_requested_at = max(attach_requested_at, ?) WHERE id = ?`, at, at, sid)
			return err
		}
		// A thread reopened with no conversation to resume is told what it
		// said before with its first input, which an attach does not have:
		// refused before anything changes, or the wake would fail it.
		var conversation string
		if err := tx.QueryRowContext(ctx, `SELECT agent_session_id FROM sessions WHERE id = ?`, sid).Scan(&conversation); err != nil {
			return fmt.Errorf("core: attach to thread %d: %w", number, err)
		}
		if conversation == "" {
			return fmt.Errorf("core: attach to thread %d: it has no conversation to resume; send it a message first, which starts one: %w",
				number, session.ErrRefused)
		}
		wake = true
		if err := a.c.Machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.Wake}); err != nil {
			return err
		}
		fi, _ := json.Marshal(FirstInput{Webhook: a.caller.Webhook, AcceptedOperation: control.OpAttach, Principal: a.caller.Principal, From: a.caller.From, Via: a.caller.Via, Wake: true, NoInput: true})
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET first_input = ?, launch = 1,
			attach_requested_at = max(attach_requested_at, ?) WHERE id = ?`, string(fi), a.c.now().UnixMilli(), sid); err != nil {
			return fmt.Errorf("core: wake: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if wake {
		if err := a.c.wake(ctx, sid, a.caller.Principal); err != nil {
			if a.c.Placement != nil && (remote || errors.Is(err, ErrPlacementWait) || a.c.uncertainLocalLaunch(ctx, sid)) {
				if saveErr := a.c.waitForMachine(ctx, sid, err); saveErr != nil {
					return 0, saveErr
				}
				return 0, fmt.Errorf("core: attachment is waiting on its recorded machine: %w", ErrPlacementWait)
			}
			if ferr := a.c.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "resume: " + err.Error()}); ferr != nil {
				a.c.Log.Error("recording a failed resume", "session", sid, "err", ferr)
			}
			return 0, fmt.Errorf("core: attach to thread %d: resume: %w", number, err)
		}
	}
	return sid, nil
}

func (a *api) AttachTerminal(ctx context.Context, id control.ThreadID) (control.Attachment, error) {
	if _, err := a.actThread(ctx, control.OpAttach, "AttachTerminal", id); err != nil {
		return control.Attachment{}, err
	}
	if err := a.c.requireCheckedMachine(ctx, id); err != nil {
		return control.Attachment{}, err
	}
	sid, err := a.attachmentSession(ctx, id, "AttachTerminal", false)
	if err != nil {
		return control.Attachment{}, err
	}
	wctx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	sock, err := a.c.Runner.AttachSocket(wctx, sid)
	if err != nil {
		return control.Attachment{}, err
	}
	return control.Attachment{Socket: sock, Number: int64(id)}, nil
}

func (a *api) AttachWorker(ctx context.Context, id control.ThreadID) (control.WorkerAttachment, error) {
	if _, err := a.actThread(ctx, control.OpAttach, "AttachWorker", id); err != nil {
		return control.WorkerAttachment{}, err
	}
	if err := a.c.requireCheckedMachine(ctx, id); err != nil {
		return control.WorkerAttachment{}, err
	}
	sid, err := a.attachmentSession(ctx, id, "AttachWorker", true)
	if err != nil {
		return control.WorkerAttachment{}, err
	}
	runner, ok := a.c.Runner.(interface {
		WorkerAttachment(context.Context, int64) (control.WorkerAttachment, error)
	})
	if !ok {
		return control.WorkerAttachment{}, fmt.Errorf("core: worker attachment is unavailable: %w", session.ErrRefused)
	}
	return runner.WorkerAttachment(ctx, sid)
}
