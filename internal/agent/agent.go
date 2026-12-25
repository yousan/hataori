// Package agent declares a coding agent, as seen by the core.
//
// An adapter has two parts: a launch description, and a Codec that turns
// what the agent reports into events and does no I/O. Adapters register a
// Factory under a name; the name is used only as a key and as a path segment.
package agent

import (
	"context"
	"errors"
	"time"

	"github.com/yousan/hataori/internal/registry"
)

// Adapter is one coding agent.
type Adapter interface {
	// Probe reports whether the agent is installed and logged in. It reads
	// no settings of the directory it runs in: files there do not choose
	// the login it reports.
	Probe(ctx context.Context, spec Spec) (Health, error)

	// Launch returns how to start the agent for spec: a new session,
	// or a resumed one when spec.ResumeID is set.
	Launch(spec Spec) (Launch, error)

	// NewCodec returns the translator for one running session.
	NewCodec(spec Spec) Codec
}

// ErrNoCodeBack is returned by LoginCode, for every code, when the login
// takes no code back: the owner only enters ShowCode on the link's page.
var ErrNoCodeBack = errors.New("agent: this login takes no code back")

// LoginFlow is implemented by an adapter whose agent can be logged in again
// from chat. hataori runs the agent's own login command and passes on what it
// prints and the owner's code; it keeps neither. An adapter that does not
// implement it is still an Adapter; its login outages are only reported.
type LoginFlow interface {
	// LoginLaunch returns the login command, with the same config directory
	// as sessions started from spec.
	LoginLaunch(spec Spec) (Launch, error)
	// LoginDecode reads one line the login command printed.
	LoginDecode(line []byte) LoginStep
	// LoginCode returns the bytes that hand a code to the login command.
	// A flow that takes no code back returns ErrNoCodeBack for every code, including empty.
	LoginCode(code string) ([]byte, error)
}

// LoginDirs is implemented by an adapter that can tell whether a session's
// own configuration directory (Spec.ConfigDir) is the one its other sessions
// have anyway.
type LoginDirs interface {
	// LoginDir returns the configuration directory that holds the login of a
	// session started from spec, "" for the one of a session with no
	// directory of its own.
	LoginDir(spec Spec) string
}

// LoginDir returns the configuration directory that holds the login of a
// session of adapter a started from spec, "" for the one of a session with
// no directory of its own: sessions with the same one are logged in and out
// together.
func LoginDir(a Adapter, spec Spec) string {
	if l, ok := a.(LoginDirs); ok {
		return l.LoginDir(spec)
	}
	return spec.ConfigDir
}

// LoginStep is what a line of the login command means: a link to show
// (with a code to show beside it, if the agent gives one), a request for a
// code, a refusal with its text, or nothing (the zero value). The link and
// ShowCode may arrive separately, with ShowCode after the link.
type LoginStep struct {
	Link      string // a sign-in link for the owner
	ShowCode  string // a code the owner enters on the link's page
	WantsCode bool   // the command waits for the code the page showed
	Refused   string // the command rejected a code, with its text
}

// WorkerAdapters can build a worker-local adapter without ambient pass_env
// additions. Probes and launches retain only the adapter's fixed user/login
// environment. A resident refuses adapters without this contract.
// Explicit adapter-owned configuration is still local operator authority.
type WorkerAdapters interface {
	ForWorker() Adapter
}

// FollowSources identifies files actually named by one line from this
// session's agent. The resident calls it on its own retained output, never on
// a path supplied by the main. It grants only read handles for this run.
// Implementations do no I/O and use the same captured format as their codec.
type FollowSources interface {
	FollowSources(Source, []byte) []string
}

// FirstOpen is implemented by an adapter whose agent asks a person something
// the first time it is opened on a machine, which no session gets past.
type FirstOpen interface {
	// NeverOpened is whether that is still to come for a session started
	// from the spec. It only reads, and is false when it cannot tell.
	NeverOpened(Spec) bool
}

// Health is the result of Probe.
type Health struct {
	// SharedLogin is positive evidence of API-key or third-party billing.
	// False, including an unknown status, requires owner-only admission.
	SharedLogin bool
	Installed   bool
	LoggedIn    bool
	// Unknown means the probe could not establish installation/login state.
	// Installed may still be true when only the login check was inconclusive.
	// It never means logged out, and cannot authorize new work.
	Unknown bool
	Version string
	Detail  string // why not, when either is false
}

// Advisor is implemented by an adapter that can say how a person corrects
// what Probe found.
type Advisor interface {
	// Advice returns, for a Health that is not Unknown and says that the
	// agent is not installed or not logged in, what is wrong and what to do
	// about it, in a sentence that names the command and the setting.
	Advice(Health) string
}

// Launch is everything the session host needs to start an agent.
type Launch struct {
	Argv     []string
	Env      []string
	Terminal bool              // run on a pseudo-terminal instead of pipes
	Files    map[string][]byte // written into the session's state directory first
	// Confined says the launch confines the session as Spec.Confine asks.
	// A confined spec whose launch does not say so is never started, so an
	// adapter that knows nothing of confinement refuses it.
	Confined bool
	// NoMentions says that the agent takes nothing in a text that the
	// session is given as input, whoever wrote it, for a mention: its own
	// notation for a file, a resource or another agent (such as an "@"
	// before a path) that makes it put what is named into the conversation.
	// A confined spec whose launch does not say so is never started either.
	NoMentions bool
	// NoWriteTools says that the launch leaves the agent no tool of its own
	// that writes a file or starts something that could: what the session
	// writes, it writes with the tools of the spec's MCP servers. A confined
	// spec whose launch does not say so is never started either.
	NoWriteTools bool
	// NoCommands says that the agent takes nothing that the session is given
	// as input, whoever wrote it, for one of its own commands, such as a
	// shell command or a command that changes what the session may do: the
	// session's input is always a prompt. A confined spec whose launch does
	// not say so is never started either.
	NoCommands bool
	// NoProjectSettings says the launch leaves the project's settings out,
	// as Spec.NoProjectSettings asks. Unless it is confined, such a spec is
	// never started without it either.
	NoProjectSettings bool
	// Found is what the launch found in Spec.Dir that trusting the workspace
	// would load (Spec.Found); nil when the adapter did not look.
	Found *Found
}

// Source says where a line came from: Output (the agent's output on pipes),
// Hook (a call from the agent's hook command), File (a file the codec asked
// to follow) or Screen (what the agent wrote to its terminal).
type Source int

// The values of Source.
const (
	Output Source = iota
	Hook
	File
	// Screen is the agent's terminal output, the bytes as the terminal got
	// them and not cut into lines, each call carrying what came after the
	// last. It is given only to a codec that asked for it
	// (Actions.WatchScreen), and only until the codec ends the watch
	// (Actions.StopScreen); after that the terminal is not read until the
	// codec asks again. A watch asked for after Open starts where the
	// terminal stands then, mid-stream.
	Screen
)

// Codec turns what an agent reports into events, and requests into what the
// agent accepts. It does no I/O, so it is tested against captured output.
type Codec interface {
	// Open returns what to do first, if anything.
	Open() Actions
	// Decode translates one reported line.
	Decode(src Source, line []byte) Actions
	// Input translates a user message.
	Input(in Input) (Actions, error)
	// Answer translates the answer to an approval or a question.
	Answer(a Answer) (Actions, error)
	// Interrupt returns how to stop the running turn. A codec that still
	// holds the turn's input back may drop it and end the turn instead:
	// TurnEnded with Interrupted and the Input.ID.
	Interrupt() Actions
	// Tick tells the codec the time, so that it can act on its deadlines
	// without a clock of its own. The caller calls it every second or so.
	Tick(now time.Time) Actions
}

// TurnAttributor correlates native lifecycle segments with durable machine
// turns. Restoration changes metadata only: it must not produce actions,
// acknowledge input, or restore terminal editor state. This is internal to
// the runner and codec, not part of the control protocol.
type TurnAttributor interface {
	TurnAttribution() TurnAttribution
	RestoreTurnAttribution(TurnAttribution)
}

type TurnAttribution struct {
	Current int64            `json:"current"`
	Waiting bool             `json:"waiting,omitempty"`
	Native  string           `json:"native,omitempty"`
	Turns   map[string]int64 `json:"turns,omitempty"`
}

// InputRefuser releases a codec's attempted inputs when the machine proves
// that their encoded actions cannot be sent. Remote codecs implement it so a
// transport limit fails those inputs visibly without waiting for a response
// that can never arrive, or ending an unrelated running turn.
type InputRefuser interface {
	RefuseInput(ids []string, reason Reason) Actions
}

// LineTooLong is implemented by a codec that can tell what the agent's next
// line means when it is too long for the runner to read, so it is never
// decoded. The runner asks once, before it ends the session as it does for
// any such line, and applies the events returned as decoded ones. A codec
// returns events only while the line can only be its agent's answer to
// resuming the conversation: SessionEnded with CannotResume, so that the
// session is replaced as for an answer that it has no conversation. It
// returns none at any other point; the session then just ends.
type LineTooLong interface {
	LineTooLong() Actions
}

// ClockedTicker separates paused main delivery deadlines from a worker hook's
// wall-clock expiry. Other codecs use Tick with the active clock alone.
type ClockedTicker interface {
	TickClocks(active, wall time.Time) Actions
}

// HookReconciler withdraws requests whose original waiting host hook expired.
// The caller supplies only a verified inventory of this session's live hooks,
// after draining retained output. Native pipe requests do not implement it.
type HookReconciler interface {
	ReconcileHooks(waiting []string) Actions
}

// WrittenInputRecovery reconstructs correlated ordinary writes around retained
// output replay. Prepare receives written inputs on a fresh codec before Decode;
// Restore receives the complete correlated subset (nonempty Command) after
// replay. Legacy writes use Input as before. Neither method may write input.
// Restore may acknowledge a proven accepted write or queue a proven rejection
// for a later normal Tick. Missing evidence never authorizes a resend.
// IdleOnly input retains its separate deferred delivery contract.
type WrittenInputRecovery interface {
	PrepareWrittenInputs([]Input) error
	RestoreWrittenInputs([]Input) (Actions, error)
}

// Actions is what the caller of a Codec does next.
type Actions struct {
	Events []Event // for the core
	// Keys is the input of an agent in a terminal, in order: pastes and
	// named keys, which the terminal's holder encodes (design, section 4.3).
	Keys []Part
	// Write is the input of an agent on pipes, in order: bytes for its
	// standard input, unchanged.
	Write  [][]byte
	Reply  []HookReply // to hook calls that are waiting for an answer
	Follow []string    // files to start following, such as a transcript
	// Inputs are the Input.IDs of the inputs that Keys or Write carries,
	// whichever call produced it: the caller records them as written before
	// it hands them over.
	Inputs []string
	// InputText records the text actually written for each Input.ID, when
	// the codec needs it to recognise the input after a restart. The caller
	// stores it with Inputs before writing, and returns it as WrittenText.
	// A missing entry leaves recognition to the codec's compatibility rules.
	InputText map[string]string
	// InputCommands records exact pipe commands by input ID for correlation
	// with retained responses after reconnect. These bytes are evidence only:
	// recording them never authorizes retrying an uncertain write.
	InputCommands map[string][][]byte
	// KeysFailed, if set, is called at once when Keys could not be handed
	// over, before any other call of the codec: nothing of them reached the
	// terminal (nothing), or part of them may have. The codec then does not
	// go on as if it had pressed them, and what it does about the input is
	// its own (design, section 4.3).
	KeysFailed func(nothing bool)
	// NotInterrupted, from Interrupt only, says that the agent has nothing
	// that the interrupt could stop yet, such as input whose last key was not
	// handed over: what it holds stays, and the turn is not stopped.
	NotInterrupted bool
	// InterruptReason explains NotInterrupted to the person who asked.
	InterruptReason string
	// WatchScreen asks for the terminal's output (Source Screen) until the
	// codec says StopScreen: for what no hook reports, such as a start-up
	// dialog, or whether the agent reads keys yet. From Open, the output
	// comes from the agent's start. From a later call, only a codec that
	// Open let watch may ask again, after its watch ended: the output comes
	// from where the terminal stands then, and only for a session whose
	// own host holds its terminal; for a session on another machine or one
	// taken in, the runner ignores it and the codec gets no output. A codec
	// rebuilt after a restart is not opened, so it never watches. When one
	// Actions asks for the screen and ends the watch, the watch ends first.
	WatchScreen bool
	// StopScreen ends the watch, from any call: the codec needs the screen
	// no more. A codec that watches must end the watch itself; the session
	// reporting SessionReady does not.
	StopScreen bool
}

// Part is one piece of input for an agent in a terminal: a paste when Key
// is empty, else one named key.
type Part struct {
	Paste string // delivered as one bracketed paste, its bytes unchanged
	Key   Key
}

// Key is a name from a fixed table. A terminal's holder maps every name or
// refuses the whole input; it never guesses.
type Key string

// The named keys.
const (
	Enter  Key = "Enter"
	Escape Key = "Escape"
	Up     Key = "Up"
	Down   Key = "Down"
)

// HookReply answers one hook call that is waiting.
type HookReply struct {
	Call string // the id the session host gave the waiting call
	Body []byte // what the hook command prints
}

// Spec describes one session of an agent.
type Spec struct {
	Dir          string // workspace
	StateDir     string // settings, attachments, extra instructions; outside the workspace
	ResumeID     string
	Model        string
	Effort       string
	Instructions string // appended to the agent's own
	Approvals    Policy // allow everything, or ask in chat
	// Confine, when set, starts the session confined (design, section
	// 7.1): no shell, no subagent and no other tool that runs a command,
	// reaches the network or wakes the agent later; file tools only in Dir;
	// and no MCP servers but Confine.MCP, none of the user's, the project's
	// or a plugin's. An adapter that cannot do all of it refuses the launch,
	// and an ordinary spec leaves it nil.
	Confine *Confinement `json:",omitempty"`
	// TrustFiles are the files a start-up dialog may say the workspace
	// loads, such as a project settings file, that an ordinary session may
	// be let past the dialog for (design, section 3.5). A dialog that names
	// any other file is not answered, and the start fails as blocked at
	// start, naming them. A confined session ignores those files, so the
	// list does not matter to it.
	TrustFiles []string `json:",omitempty"`
	// NoProjectSettings leaves the repository's own settings out of every
	// launch of the session: the project's and the local settings files,
	// with their hooks and commands, never load, and a start-up dialog that
	// names only such files may be answered (#590). The repository's code
	// and instructions are still read. A confined session leaves them out
	// already.
	NoProjectSettings bool `json:",omitempty"`
	// TakenIn is a session that a person started in their own window and
	// hataori took in (design, section 4.8): it is past its start, and runs
	// as ResumeID with Model. Its codec starts ready, as one rebuilt after a
	// restart does; Open reports SessionReady at once and watches no
	// screen. Nothing launches it.
	TakenIn bool `json:",omitempty"`
	// ConfigDir is the agent's configuration directory, when the session
	// must run with one other than the daemon's: the one the window of a
	// session taken in used, for its resume under hataori's own host.
	ConfigDir string `json:",omitempty"`
	// ConfigDirDefault records that ConfigDir was the agent's default under
	// its original home, rather than an explicit configuration override.
	// It survives resuming a session after its taken-in window has closed.
	ConfigDirDefault bool `json:",omitempty"`
	// Found is what the launch of this session found in Dir (Launch.Found):
	// the runner sets it from the launch it starts on the machine that holds
	// the workspace, and nil means nobody looked, as for a session started
	// on another machine. A codec that needs it to answer a start-up dialog
	// does not answer one without it.
	Found *Found `json:",omitempty"`
}

// Found is what a launch found in the workspace for a start-up dialog that
// asks to trust the folder without naming what trusting it loads: the paths,
// relative to the workspace, of the files and directories that could run
// code once it is trusted, as the adapter's package defines them. A path the
// launch could not check is in Loads too.
type Found struct {
	Loads []string `json:",omitempty"`
}

// Confinement is what a confined session may use besides its file tools.
type Confinement struct {
	// MCP are the session's only MCP servers, each started on stdio. They
	// may carry credentials for one launch, so the runner never stores them.
	MCP []MCPServer
	// Awaits names those of MCP that report (MCPServer.Reports). It holds no
	// credential, and the runner stores it: the session's codec, which is
	// not given MCP, knows from it what a first input may wait for.
	Awaits []string `json:",omitempty"`
}

// MCPServer is an MCP server the agent starts on stdio.
type MCPServer struct {
	Name string   // the name its tools are listed under
	Argv []string // the command and its arguments
	Env  []string // NAME=value, added to the agent's environment for it

	// Reports is set for a server that says once when the agent has its
	// tools: it hands the value of MCPReportEnv, when its environment has
	// one, to the session's host as a hook call that does not wait, after it
	// answered the agent's first request for the list of its tools. The
	// adapter gives it the value, which its codec reads back.
	Reports bool `json:",omitempty"`
}

// MCPReportEnv is the variable that holds what a server that reports
// (MCPServer.Reports) hands to the session's host.
const MCPReportEnv = "HATAORI_MCP_REPORT"

// Policy says what happens to the agent's permission requests.
type Policy int

// The values of Policy.
const (
	AllowAll  Policy = iota // allow every request without asking
	AskInChat               // turn each request into a Request event
)

// Input is a user message for the agent.
type Input struct {
	// IdleOnly forbids delivery into an existing native turn. It is used
	// only by explicitly deferred management input, not immediate sends.
	IdleOnly bool
	// Command is the exact recorded pipe action, with Written.
	// A supporting codec restores its request correlation from these bytes;
	// it must not infer delivery from equal text or an unrelated turn.
	Command [][]byte
	// ID names the input for its report: the codec returns it in the
	// TurnStarted event of the turn that reports the input. It is opaque to
	// the codec, and may be empty.
	ID   string
	Text string
	// Written says the input was written to the agent before the caller
	// restarted, and its report has not been read. The codec records it as
	// written and waiting for its report. It never retries an uncertain write;
	// WrittenInputRecovery may queue a fallback only after proven rejection.
	Written bool
	// WrittenAt is the original write in the same active clock as Tick.
	// Zero preserves compatibility with an older runner without a timestamp.
	WrittenAt time.Time
	// WrittenText, with Written, is the text the codec recorded when the
	// input was written. nil means that no text was recorded, rather than
	// that an empty text was written.
	WrittenText *string
	// Earlier says, with Written, that a caller from before this field
	// wrote it, maybe to the agent that runs now, with the codec it had
	// then: that codec may have written it otherwise than this one does.
	Earlier bool
}

// Answer answers a Request event.
type Answer struct {
	Request string   // Event.Request.ID
	Text    string   // a free-text answer to a question
	Choices []string // chosen options, for a question with choices
	Allow   bool     // the decision, for an approval
}

// Kind is the kind of an Event.
type Kind int

// The kinds of Event.
const (
	Unknown Kind = iota
	SessionReady
	TurnStarted
	Text
	ToolStarted
	ToolEnded
	SubagentStarted
	SubagentEnded
	Request
	RequestWithdrawn
	FileOut
	Usage
	TurnEnded
	SessionEnded
	// Limits is the remaining usage of the agent's account. It belongs to
	// no turn and changes no state; the core keeps the newest per agent.
	Limits
	// InputTaken reports an input taken into an already running turn.
	InputTaken
	// InputWaiting reports a delayed terminal handoff without ending a turn.
	InputWaiting
	// PlanUpdated replaces the current turn's visible checklist (Text).
	PlanUpdated
)

// Starter says who started a turn.
type Starter int

// The values of Starter.
const (
	ByCaller   Starter = iota // input sent through the core
	ByAgent                   // the agent itself, after a background task
	ByTerminal                // a person at the agent's terminal
)

// EndStatus says how a turn ended.
type EndStatus int

// The values of EndStatus.
const (
	Completed EndStatus = iota
	Interrupted
	Failed
)

// Reason says why a turn failed.
type Reason string

// The reasons a turn fails.
const (
	Limit          Reason = "limit"
	Login          Reason = "login"
	APIError       Reason = "api_error"
	Unavailable    Reason = "unavailable" // provider rejects access; not a quota reset or a login flow
	Crashed        Reason = "crashed"
	BlockedAtStart Reason = "blocked at start"
	NotDelivered   Reason = "not delivered"            // input the agent never reported receiving
	NotTaken       Reason = "the window took no input" // input of which nothing could be handed over
	CannotResume   Reason = "cannot resume"            // SessionEnded: the agent no longer has the conversation
	WrongSession   Reason = "resumed another session"  // SessionEnded: a resume reported another session id
)

// Event is one thing the agent did. Seq orders the events of one session.
// Each Kind uses only the fields it needs.
type Event struct {
	Seq  uint64
	Kind Kind

	// NativeTurn and Turn are internal lifecycle correlation, never wire
	// fields. Turn is the expected machine turn of a completion; zero is
	// unbound (a native start in the same uncommitted batch).
	NativeTurn string `json:"-"`
	Turn       int64  `json:"-"`

	SessionID string // SessionReady, SessionEnded: the agent's own session id
	Model     string // SessionReady: the model the agent reports
	Effort    string // SessionReady: the effort the agent reports

	Text  string // Text: the text; Unknown: the line; SessionEnded before the session was ready: what a person may read about why; TurnStarted by ByTerminal: the prompt typed, when the agent reports it; TurnEnded with Failed: the provider's explanation
	Final bool   // Text: the turn's final answer

	StartedBy Starter // TurnStarted
	Input     string  // InputWaiting: the delayed input; TurnStarted, InputTaken: the Input.ID of the input this turn reports; TurnEnded with NotDelivered or NotTaken: of the input never reported; TurnEnded with Interrupted: of the input that is not written any more; "" when none or not known

	// RetainInput, on TurnEnded, keeps Input pending for a later report even
	// though the turn failed. Its text may still be in the terminal editor;
	// reconnecting must preserve the codec's protection against appending to it.
	RetainInput bool

	Tool string // ToolStarted, ToolEnded: the tool's name or label; SubagentStarted, SubagentEnded: the subagent's name or type
	ID   string // ToolStarted, ToolEnded, SubagentStarted, SubagentEnded: pairs start and end
	// Parent is, for ToolStarted and ToolEnded, the ID of the subagent the
	// tool runs in; empty for the agent's own tools.
	Parent string
	// Activity is bounded, scrubbed user-visible tool arguments/results.
	// It never contains provider envelopes or hidden model messages.
	Activity string `json:",omitempty"`
	// Summary is the adapter's bounded, scrubbed display for a tool step.
	// File-step paths are relative to Spec.Dir; command previews retain the
	// selected command words. Consumers never need to interpret native tool
	// arguments to display it.
	Summary string `json:",omitempty"` // ToolStarted

	Request *RequestInfo // Request; RequestWithdrawn uses only its ID

	File string // FileOut: the path of a file the agent hands over
	// More are, for FileOut, further files handed over with File, in
	// order; Caption is the text that goes with them.
	More    []string
	Caption string

	Status     EndStatus // TurnEnded
	Reason     Reason    // InputWaiting: why it waits; TurnEnded when failed; SessionEnded: why, as the agent says or CannotResume, WrongSession, BlockedAtStart
	Background int       // TurnEnded, Request: background tasks still running, whatever the Status: what the agent listed, or the last count corrected by what it reported since
	// Subagents are, for TurnEnded and Request, the subagents among the Background tasks,
	// by the ids of their SubagentStarted.
	Subagents []string
	// Trust is, for SessionEnded with BlockedAtStart, every file a start-up
	// dialog asked to trust, as it named them (or, for a dialog that names
	// none, as Spec.Found does), when the start was blocked
	// because the session may not trust some of them. A person may let
	// exactly these through (Spec.TrustFiles).
	Trust []string

	Usage *UsageCount // Usage: the counts the agent reports
	// Late is, for Usage, that the counts are of the turn that ended last,
	// read after its end: an agent may record a turn's last message only
	// after it reported the end (the adapter's package says which agent
	// does). The core counts them toward that turn, not toward one running
	// now.
	Late bool

	Limits *LimitReport // Limits: the windows the agent reports
}

// LimitReport is what a Limits event reports. At is when the agent gave
// the value, which a codec takes from the line it read, not from a clock;
// Every is the expected interval for a fresh observation; without one,
// consumers show the report as stale after that interval.
type LimitReport struct {
	At      time.Time
	Every   time.Duration
	Windows []LimitWindow
	// Cached means unchanged normalized windows may be old cached values.
	// The session machine retains their first/change observation time,
	// independently of changes to other windows. False denotes a fresh read.
	Cached bool
}

// LimitWindow is one usage window as the agent names it. Minutes and
// Resets are zero when the agent does not say.
type LimitWindow struct {
	Name    string
	Minutes int64
	Used    int // percent, 0 to 100
	Resets  time.Time
}

// UsageCount is what a Usage event reports: tokens of the running turn so
// far (of the turn that ended last, for a Usage event that is Late), each
// count the total since the turn started, and the context use.
type UsageCount struct {
	Model       string // the model the tokens were used with; "" when not said
	Input       int64
	Output      int64
	CacheRead   int64
	CacheWrite  int64
	ContextUsed int64 // tokens in the context now; with ContextSize
	ContextSize int64 // the context window; 0 when the agent does not say
}

// RequestInfo is a question or approval the agent asks.
type RequestInfo struct {
	ID       string
	Approval bool // an approval rather than a question
	// NonBlocking marks an asynchronous question that leaves the agent's
	// turn running. Approvals always block; false preserves older adapters.
	NonBlocking bool `json:",omitempty"`
	Text        string
	Choices     []string
	Multi       bool // several of Choices may be chosen at once
}

// Factory makes an Adapter from its section of the instance's config,
// which is opaque to everything but the adapter, except for the keys
// "model" and "effort": hataori reads those as the defaults of the
// agent's threads and takes them out of settings.
type Factory func(settings []byte) (Adapter, error)

var adapters registry.Registry[Factory]

// Register registers an adapter's Factory under name. Registering a name twice
// is an error.
func Register(name string, f Factory) error { return adapters.Register(name, f) }

// Lookup returns the Factory registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Names returns the names of the registered adapters.
func Names() []string { return adapters.Names() }
