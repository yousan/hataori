// Package instance opens one hataori instance: its root directory, its
// config and its lock. An instance reads and writes only under its root.
package instance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/agentupdate"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/registry"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/workspace"
)

// ConfigFile is the config's path relative to the root.
const ConfigFile = "config/hataori.json"

// Config is an instance's config, parsed once at start-up.
type Config struct {
	// ChatIDs are the ids of people that the config names, each with its
	// key, so that a driver that knows its service's ids can check them.
	ChatIDs  []ChatID
	Owner    string // the name of the person who owns the instance
	Language string // "language": chat message language, en when absent
	// People resolves ids to people and says who may act in a scope
	// (design, section 5.5). Never nil.
	People *people.Directory
	// OldForm is set when the config has no "people": its owner and
	// posters were raw ids, converted into People.
	OldForm bool
	// Agent is "agent": the adapter new threads run unless their scope or
	// order names another. The one adapter when the key is absent and only
	// one is configured.
	Agent   string
	Trigger string        // the word that starts a thread
	Idle    time.Duration // idle period before a session is put to sleep
	Model   string        // default model of a scope without one; empty for the agent's own default
	Effort  string        // default effort of a scope without one; empty for the agent's own default
	// MaxResidentAgents is "max_resident_agents": zero or absent leaves
	// the managed agent count unlimited. Protected sessions may exceed it.
	MaxResidentAgents int
	// ContextBytes caps, in bytes, the thread's earlier inputs and final
	// answers given to a session that replaces one whose conversation the
	// agent no longer has (section 4.5). "context_bytes"; 8192 when absent.
	ContextBytes int
	Scopes       []Scope
	// Repositories sets the environment of local launches in each repository's
	// workspaces. Addresses are matched exactly as in an order.
	Repositories []Repository
	// Machines includes the implicit local machine. These are configuration
	// and identity records; worker execution and placement are separate.
	Machines         []Machine
	MachineAwayGrace time.Duration
	// LoginRelay is whether a login outage starts the agent's login
	// command for the owner (section 4.7); "login_relay": false switches it
	// off, and the alert stays.
	LoginRelay bool
	// ReportOffers sends private failure draft offers; default true.
	ReportOffers      bool
	ReportDSN         string
	ReportPrivacyNote string
	// ProgressLogs publishes detailed per-turn tool activity; default true.
	ProgressLogs    bool
	ProgressLogMode activity.Mode
	// HostTerminals is whether the owner may list and read the terminals on
	// the host that hataori does not own (section 7.2); "host_terminals",
	// off when absent.
	HostTerminals bool
	// HostInput is whether the owner may type into tmux panes on the host
	// that hataori does not own (section 7.2); "host_input", off when
	// absent. It needs HostTerminals.
	HostInput bool
	// Holder is what holds the terminal of the agents hataori starts in
	// one (design, section 4.3): "holder", HolderHost (hataori's own
	// session host) when absent, or HolderTmux. An agent on pipes is always
	// hataori's own host's.
	Holder string
	// HostInputIdle ends an operation of a pane after this long without a
	// key: "host_input_idle", 5 minutes when absent, at least one second.
	HostInputIdle time.Duration
	// TerminalCols and TerminalRows are the size of the terminal an agent
	// session runs in, for an agent that runs in one: "terminal_size". Both
	// are 0 when the key is absent, and the session host then makes the
	// terminal 80×24.
	TerminalCols, TerminalRows int

	// Dashboard is how the instance serves its dashboard (section 7.2);
	// nil when the config has no "dashboard" section.
	Dashboard *Dashboard

	// Cleanup is how workspaces are removed (section 4.6): the "cleanup"
	// section, with its defaults when absent.
	Cleanup Cleanup

	// Drivers, Adapters and Forges hold each driver's, adapter's and forge's
	// own section of the config, by registered name, unparsed.
	Drivers  map[string][]byte
	Adapters map[string][]byte
	Forges   map[string][]byte
	// AgentDefaults holds the model and effort keys of each adapter section,
	// by adapter name, taken out of Adapters.
	AgentDefaults map[string]AgentDefaults
	// AgentUpdates and AgentInstallations are operator-only update policy.
	// Common keys are removed from Adapters before adapter factories run.
	AgentUpdates       agentupdate.Policy
	AgentInstallations map[string]agentupdate.AdapterPolicy

	// Plugins is the "plugins" list, each entry unparsed: internal/plugin
	// reads and checks it. Nil when the config has none.
	Plugins []json.RawMessage
}

// The holders of the "holder" key.
const (
	HolderHost = "host" // hataori's own session host
	HolderTmux = "tmux" // a window of hataori's own on the default tmux server
)

// AgentDefaults are the model and effort keys read from an adapter section.
type AgentDefaults struct{ Model, Effort string }

// Repository is one entry of the top-level "repositories" list.
type Repository struct {
	URL string            `json:"url"`
	Env map[string]string `json:"env"`
}

// Scope is the config of one scope.
type Scope struct {
	// ProgressLogs inherits the global value unless explicitly overridden.
	ProgressLogs    bool
	ProgressLogMode activity.Mode

	Key     string   // opaque; for chat, a channel
	Name    string   // what the dashboard calls it; empty for its channel's name, else its key
	Client  string   // name of the client that owns the scope
	Enabled bool     // whether threads may be started in it
	Agent   string   // "agent": the adapter of threads started here; empty for Config.Agent
	Model   string   // default model; empty for the agent's own default
	Effort  string   // default effort; empty for the agent's own default
	Calls   string   // channel calls: "worker" or "conversation"
	Repo    string   // default repository for channel calls that start workers
	People  []string // names of the people who may act here besides the owner
	// Machines restricts ordinary starts. Nil permits all configured machines;
	// a non-nil empty list permits none. Confined threads stay local.
	Machines []string
	Unlisted bool // stored scope omitted from config; never set by config parsing
	FromApp  bool // added by the desktop app, in no config file; never set by config parsing
	// ShowIn lists the channels, besides the scope's own, where its threads
	// may be shown, each as "<client>:<channel>" (design, section 5.2).
	ShowIn []string
	// TrustFiles are the files, such as a project settings file, that a
	// start-up dialog of a new workspace may name and that hataori may let
	// this scope's threads past it for (agent.Spec.TrustFiles); empty for
	// none.
	TrustFiles []string
	// Supervisor is the scope's supervisor (design, section 7.1); nil when
	// the scope names none.
	Supervisor *Supervisor
	// Fallback is "fallback": the agent that the scope's worker threads are
	// to move to when their own agent's usage window is used up (#2144);
	// nil when the scope names none. core.WorkerFallbacks acts on it.
	Fallback *WorkerFallback
	// ArchiveWhenAsleep archives the chat threads that hataori opened for
	// the scope's threads when the thread goes asleep or is closed, where
	// the chat service can archive (surface.Limits.SetThread).
	ArchiveWhenAsleep bool
	// Language is "language": the chat catalog language of messages shared
	// in the scope's threads, "en" or "ja"; empty inherits Config.Language.
	Language string
}

// WorkerFallback is a scope's "fallback" section.
type WorkerFallback struct {
	Agent  string // "agent": a name under "adapters"; required
	Model  string // "model": empty for the agent's own default
	Effort string // "effort": empty for the agent's own default
}

// Supervisor is the "supervisor" section of a scope.
type Supervisor struct {
	// Answer policy for person messages; defaults preserve called-only channels
	// and existing threads, and plain input in threads opened by hataori.
	RequireMention             bool
	RequireMentionInThreads    bool
	RequireMentionInOwnThreads bool
	IgnoreOtherMentions        bool
	// PrivateThreads permits private conversations, whose shared scope context
	// is still available to the scope's people and other conversations.
	PrivateThreads bool
	Agent          string              // "agent": the adapter that runs it; the instance's when empty
	Model          string              // "model": the selected agent's model order when empty
	Effort         string              // "effort": supervisor.DefaultEffort when empty
	Fallback       *SupervisorFallback // "fallback": explicit alternative while the main usage window is exhausted; nil disables it
	Instructions   string              // "instructions": the config's instructions, last in the config's layer of the supervisor's (#656)
	// "window_pace", "window_margin" (5 when absent) and "window_stop" (95
	// when absent): the provider window pace (#1813). Margin and Stop are
	// percentages.
	WindowPace   bool
	WindowMargin float64
	WindowStop   float64
	// Quiet is how long the supervisor's waker waits after the first event
	// that wakes it, folding the events until then into one message.
	// "quiet"; 30 seconds when absent.
	Quiet time.Duration
	// WakeEvery, when positive, holds a worker's routine turn end (it
	// completed with nothing running, left no question open, and had no
	// person's message in it) instead of waking the supervisor for it: the
	// held ones wake it at most once per WakeEvery, or go with the next wake
	// that something else starts. "wake_every"; 0 (each wakes, as any turn
	// end) when absent.
	WakeEvery time.Duration
	// OutputMax caps, in bytes, each thread's last output in a wake
	// message. "output_max"; 1024 when absent.
	OutputMax int
	// ThreadsMax is the most threads a wake message shows; the others are
	// counted in one line. "threads_max"; 20 when absent.
	ThreadsMax int
	// The budget of the scope's supervisor (design, section 7.1); 0 turns
	// a limit off. TurnsPerHour: its turns per hour, "turns_per_hour", 12
	// when absent. SendsPerHour: its sends and starts per hour,
	// "sends_per_hour", 20 when absent. TokensPerDay: its tokens per day,
	// "tokens_per_day", 2,000,000 when absent.
	TurnsPerHour int
	SendsPerHour int
	TokensPerDay int64
	// QuietHoursShare optionally caps automatic wakes during QuietHours at
	// this fraction of TokensPerDay; nil preserves the ordinary daily cap.
	QuietHoursShare *float64
	// LoopCycles is how many cycles with the supervisor a thread goes
	// through, with no person's message in between, before it no longer
	// wakes it. "loop_cycles"; 3 when absent; 0 turns the guard off.
	LoopCycles int
	// RemindersMax is the most open reminders of the scope, "reminders_max";
	// 10 when absent; with 0 the supervisor sets none.
	RemindersMax int
	// Conversations lets people of the scope start conversations with the
	// supervisor, "conversations"; true when absent. One that exists goes
	// on without.
	Conversations bool
	// ConversationsAtOnce is how many of its conversations run a turn at a
	// time, "conversations_at_once"; 3 when absent, at least 1.
	ConversationsAtOnce int
	// Repos are the repositories the supervisor works on, "repos": the
	// only ones its Start may clone. Empty: it starts no thread.
	Repos []Repo
	// Autonomy is what the supervisor does on its own (design, section
	// 7.1): AutonomyWatch, AutonomyPropose or AutonomyAct. "autonomy";
	// AutonomyPropose when absent.
	Autonomy string
	// What the daemon does with its posts (design, section 7.1, "What it
	// posts"). Report: which of a wake's final answers are posted,
	// "report": ReportEvery (the default), ReportNeeded or ReportDigest.
	// ReportEvery is how often a digest is posted, "report_every"; an
	// hour when absent. Mention: whether "@<name>" mentions, "mention":
	// MentionNamed (the default) or MentionNever. QuietHours: when no post
	// mentions anyone, "quiet_hours"; nil for never.
	Report      string
	ReportEvery time.Duration
	Mention     string
	QuietHours  *QuietHours
	// TrustedAuthors are the logins on a forge whose text the supervisor
	// is given though they have no write access to the repository,
	// "trusted_authors"; empty for none.
	TrustedAuthors []string
	// Files are host paths, "files": before each launch of the
	// supervisor's session and before each wake, the daemon copies each
	// into docs/ of the scope's directory under its base name (design,
	// section 7.1, "Its directory and its notes"). Each is absolute, and no
	// two have the same base name, also when told apart by case only.
	Files []string
	// Workers is the scoped running-worker target; zero disables capacity wakes.
	// Parsing stores the target only; wake delivery is wired separately.
	Workers int
}

// Repo is one entry of a supervisor's repos.
type Repo struct {
	// Address is the entry as written, as an order's repo: names the
	// repository; what a Start of it clones.
	Address string
	// Forge is its forge name, "<owner>/<name>", or empty for an address
	// that has none, such as a file:// one (ForgeName).
	Forge string
}

// forgePart is one part of a forge name: a name or the owner it belongs to.
var forgePart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// scpAddress is git's SSH form [user@]host:path, whose host has no '/'.
var scpAddress = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?[A-Za-z0-9.-]+:([^\s]+)$`)

// ForgeName returns the forge name of a repository's address, the
// "<owner>/<name>" that a forge knows it by: the path of a URL with a host
// (https, http, ssh or git), or of git's form [user@]host:path with a path
// that does not start with "/", when it is two parts, without a trailing
// ".git" or "/". Any other address, such as a
// local one, has none, and ForgeName returns "".
func ForgeName(address string) string {
	var at string
	if strings.Contains(address, "://") {
		u, err := url.Parse(address)
		if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		switch u.Scheme {
		case "https", "http", "ssh", "git":
		default:
			return ""
		}
		at = u.Path
	} else if m := scpAddress.FindStringSubmatch(address); m != nil && !strings.HasPrefix(m[1], "/") {
		at = m[1] // a path from "/", as of "file:/a/b", is no forge's
	} else {
		return ""
	}
	at = strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(at, "/"), "/"), ".git")
	owner, name, ok := strings.Cut(at, "/")
	if !ok || !forgePart.MatchString(owner) || !forgePart.MatchString(name) ||
		owner == "." || owner == ".." || name == "." || name == ".." {
		return ""
	}
	return owner + "/" + name
}

// The values of a supervisor's autonomy.
const (
	// AutonomyWatch: it reads, and gives no thread input; it may not ask to
	// interrupt either.
	AutonomyWatch = "watch"
	// AutonomyPropose: its sends and starts are proposals that a person of
	// the scope approves before they run.
	AutonomyPropose = "propose"
	// AutonomyAct: its sends and starts run on their own.
	AutonomyAct = "act"
)

// The values of Supervisor.Report and Supervisor.Mention.
const (
	ReportEvery  = "every"
	ReportNeeded = "needed"
	ReportDigest = "digest"

	MentionNamed = "named"
	MentionNever = "never"

	DefaultReportEvery = time.Hour
)

// QuietHours is a daily span of a supervisor's thread with no mention,
// "quiet_hours": From and To are minutes after midnight in Zone; a span
// with From after To goes across midnight. From never equals To.
type QuietHours struct {
	From, To int
	Zone     *time.Location
}

// The defaults of a supervisor's wake (decision 5 of #267).
const (
	DefaultQuiet      = 30 * time.Second
	DefaultOutputMax  = 1024
	DefaultThreadsMax = 20

	DefaultTurnsPerHour = 12
	DefaultSendsPerHour = 20
	DefaultTokensPerDay = 2_000_000

	DefaultLoopCycles = 3

	DefaultRemindersMax = 10

	DefaultConversationsAtOnce = 3
)

// SupervisorFallback selects an independently configured adapter for the
// supervisor's own thread. It never changes ordinary worker selection.
type SupervisorFallback struct {
	Agent  string `json:"agent"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type fileSupervisor struct {
	RequireMention             *bool               `json:"require_mention"`
	RequireMentionInThreads    *bool               `json:"require_mention_in_threads"`
	RequireMentionInOwnThreads *bool               `json:"require_mention_in_own_threads"`
	IgnoreOtherMentions        *bool               `json:"ignore_other_mentions"`
	PrivateThreads             *bool               `json:"private_threads"`
	Agent                      string              `json:"agent"`
	Model                      string              `json:"model"`
	Effort                     string              `json:"effort"`
	Fallback                   *SupervisorFallback `json:"fallback"`
	Instructions               string              `json:"instructions"`
	WindowPace                 bool                `json:"window_pace"`
	WindowMargin               *float64            `json:"window_margin"`
	WindowStop                 *float64            `json:"window_stop"`
	Quiet                      string              `json:"quiet"`
	WakeEvery                  string              `json:"wake_every"`
	OutputMax                  *int                `json:"output_max"`
	ThreadsMax                 *int                `json:"threads_max"`
	TurnsPerHour               *int                `json:"turns_per_hour"`
	SendsPerHour               *int                `json:"sends_per_hour"`
	TokensPerDay               *int64              `json:"tokens_per_day"`
	LoopCycles                 *int                `json:"loop_cycles"`
	RemindersMax               *int                `json:"reminders_max"`
	Conversations              *bool               `json:"conversations"`
	AtOnce                     *int                `json:"conversations_at_once"`
	Repos                      []string            `json:"repos"`
	Autonomy                   string              `json:"autonomy"`
	Report                     string              `json:"report"`
	ReportEvery                string              `json:"report_every"`
	Mention                    string              `json:"mention"`
	TrustedAuthors             []string            `json:"trusted_authors"`
	Files                      []string            `json:"files"`
	QuietHours                 *struct {
		From string `json:"from"`
		To   string `json:"to"`
		Zone string `json:"zone"`
	} `json:"quiet_hours"`
	Workers json.RawMessage `json:"workers"`

	QuietHoursShare *float64 `json:"quiet_hours_share"`
}

// ChatID is one person's id as the config names it.
type ChatID struct {
	Key    string // the config key that holds it, such as "people[0].ids[1]"
	Client string // the chat service; the old form's owner has an entry for each
	ID     string // the id on that service
}

// Dashboard is the "dashboard" section of the config: a loopback listener,
// a web listener, or both (design, section 7.2). Whether the addresses fit
// together is checked when the dashboard starts.
type Dashboard struct {
	Local *DashboardLocal // the loopback listener; nil for none
	Web   *DashboardWeb   // the web listener; nil for none
	// OldForm is true for a section in the form before the web listener:
	// "url", "tls_cert", "tls_key" or "proxy" directly in it. With TLS or a
	// proxy it is the web listener, otherwise the loopback listener.
	OldForm bool
}

// DashboardLocal is the loopback listener: "dashboard.listen".
type DashboardLocal struct {
	Listen string // the address; loopback, and the default when empty
	URL    string // the old form's "url": where its links point; made from Listen when empty
}

// DashboardWeb is the web listener: "dashboard.web", or, in the old form,
// the keys directly in "dashboard".
type DashboardWeb struct {
	Listen  string // "listen": the address to listen on
	URL     string // "url": the address people open
	TLSCert string // "tls_cert": a PEM certificate file under config/, with "tls_key"
	TLSKey  string // "tls_key": its PEM private key file under config/
	Proxy   string // "proxy": the IP address of the reverse proxy in front
	Key     string // the prefix of its keys in messages: "dashboard.web." or "dashboard."
}

// Cleanup is the "cleanup" section of the config.
type Cleanup struct {
	// Disposable lists the patterns of ignored files that are not work;
	// "disposable". Any other ignored file stops a removal.
	Disposable []string
	// UnreadableIgnore lists Linux command names guaranteed never to work
	// in workspaces; "unreadable_ignore". Empty by default.
	UnreadableIgnore []string
	// TrashRetention is how long a removed workspace stays in trash/;
	// "trash_retention", seven days when absent.
	TrashRetention time.Duration
	// OtherRoots are the roots of the other hataori instances on this host;
	// "other_roots". A remote under one does not count for a removal.
	OtherRoots []string
	// RemoveClosedAfter turns on the automatic removal pass: the workspace
	// of a thread closed for longer is removed, through the same proof as
	// hataori remove; "remove_closed_after". Zero, when absent: off.
	RemoveClosedAfter time.Duration
	// CloseAsleepAfter closes ordinary worker threads asleep longer than this.
	// Zero, when absent: off.
	CloseAsleepAfter time.Duration
	// CheckTimeout bounds one removal check, the fetch of every remote's
	// refs included; "check_timeout", DefaultCheckTimeout when absent.
	CheckTimeout time.Duration
}

// DefaultTrashRetention is the trash retention of a config that names none.
const DefaultTrashRetention = 7 * 24 * time.Hour

// DefaultCheckTimeout is the removal check's limit of a config that names
// none.
const DefaultCheckTimeout = 2 * time.Minute

type fileCleanup struct {
	UnreadableIgnore []string        `json:"unreadable_ignore"`
	Disposable       []string        `json:"disposable"`
	TrashRetention   string          `json:"trash_retention"`
	OtherRoots       []string        `json:"other_roots"`
	RemoveClosed     string          `json:"remove_closed_after"`
	CloseAsleep      json.RawMessage `json:"close_asleep_after"`
	CheckTimeout     string          `json:"check_timeout"`
}

type fileDashboard struct {
	Listen  string   `json:"listen"`
	URL     string   `json:"url"`
	TLSCert string   `json:"tls_cert"`
	TLSKey  string   `json:"tls_key"`
	Proxy   string   `json:"proxy"`
	Web     *fileWeb `json:"web"`
}

type fileWeb struct {
	Listen  string `json:"listen"`
	URL     string `json:"url"`
	TLSCert string `json:"tls_cert"`
	TLSKey  string `json:"tls_key"`
	Proxy   string `json:"proxy"`
}

// The config as written in the file.
type fileConfig struct {
	Language          json.RawMessage            `json:"language"`
	ReportDSN         string                     `json:"report_dsn"`
	ReportPrivacyNote string                     `json:"report_privacy_note"`
	ProgressLogs      *bool                      `json:"progress_logs"`
	ProgressLogMode   *string                    `json:"progress_log_mode"`
	MachineAwayGrace  string                     `json:"machine_away_grace"`
	Owner             string                     `json:"owner"`
	Agent             string                     `json:"agent"`
	People            *[]filePerson              `json:"people"`
	Trigger           string                     `json:"trigger"`
	Idle              string                     `json:"idle"`
	Resident          int                        `json:"max_resident_agents"`
	Model             string                     `json:"model"`
	Effort            string                     `json:"effort"`
	Context           *int                       `json:"context_bytes"`
	ReportOffers      *bool                      `json:"report_offers"`
	LoginRelay        *bool                      `json:"login_relay"`
	HostTerms         bool                       `json:"host_terminals"`
	HostInput         bool                       `json:"host_input"`
	InputIdle         string                     `json:"host_input_idle"`
	Holder            string                     `json:"holder"`
	TermSize          *fileTerminalSize          `json:"terminal_size"`
	Scopes            []fileScope                `json:"scopes"`
	Machines          []fileMachine              `json:"machines"`
	Dashboard         *fileDashboard             `json:"dashboard"`
	Cleanup           *fileCleanup               `json:"cleanup"`
	Forges            map[string]json.RawMessage `json:"forges"`
	Drivers           map[string]json.RawMessage `json:"drivers"`
	Adapters          map[string]json.RawMessage `json:"adapters"`
	AgentUpdates      json.RawMessage            `json:"agent_updates"`
	Plugins           []json.RawMessage          `json:"plugins"`

	Repositories []Repository `json:"repositories"`
}

type fileTerminalSize struct {
	Cols *int `json:"cols"`
	Rows *int `json:"rows"`
}

// The bounds of "terminal_size": smaller is too small for an agent's own
// screen, larger is no screen anyone reads.
const (
	MinTerminalCols, MaxTerminalCols = 40, 500
	MinTerminalRows, MaxTerminalRows = 10, 200
)

type fileScope struct {
	ProgressLogs    *bool   `json:"progress_logs"`
	ProgressLogMode *string `json:"progress_log_mode"`

	Key        string          `json:"key"`
	Name       string          `json:"name"`
	Client     string          `json:"client"`
	Enabled    bool            `json:"enabled"`
	Agent      string          `json:"agent"`
	Model      string          `json:"model"`
	Effort     string          `json:"effort"`
	Calls      string          `json:"calls"`
	Repo       string          `json:"repo"`
	People     []string        `json:"people"`
	Posters    []string        `json:"posters"`
	Supervisor *fileSupervisor `json:"supervisor"`
	Fallback   json.RawMessage `json:"fallback"` // decoded by workerFallback, to name its exact key
	ShowIn     []string        `json:"show_in"`
	TrustFiles []string        `json:"trust_files"`
	Machines   []string        `json:"machines"`
	// ArchiveWhenAsleep is "archive_when_asleep".
	ArchiveWhenAsleep bool `json:"archive_when_asleep"`
	// Language is decoded by configLanguage, as the top-level key.
	Language json.RawMessage `json:"language"`
}

type filePerson struct {
	Language   json.RawMessage `json:"language"`
	Automation bool            `json:"automation"`
	Name       string          `json:"name"`
	IDs        []string        `json:"ids"`
}

// ParseConfig parses a config. Every error is one line that names the key.
// Spaces around a string value are ignored.
func ParseConfig(data []byte) (*Config, error) {
	if err := rejectNull(data); err != nil {
		return nil, err
	}
	var f fileConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, decodeError(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("config: unexpected data after the top-level object")
	}

	mode, err := activity.ResolveMode(f.ProgressLogMode, f.ProgressLogs, activity.FinalOnly)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	c := &Config{
		LoginRelay:        f.LoginRelay == nil || *f.LoginRelay,
		ReportOffers:      f.ReportOffers == nil || *f.ReportOffers,
		ReportDSN:         strings.TrimSpace(f.ReportDSN),
		ReportPrivacyNote: strings.TrimSpace(f.ReportPrivacyNote),
		ProgressLogs:      mode != activity.Off,
		ProgressLogMode:   mode,
		HostTerminals:     f.HostTerms,
		HostInput:         f.HostInput,
		HostInputIdle:     5 * time.Minute,
		Owner:             strings.TrimSpace(f.Owner),
		Agent:             strings.TrimSpace(f.Agent),
		Trigger:           strings.TrimSpace(f.Trigger),
		Model:             strings.TrimSpace(f.Model),
		Effort:            strings.TrimSpace(f.Effort),
		Forges:            raw(f.Forges),
		Drivers:           raw(f.Drivers),
		Adapters:          raw(f.Adapters),
		Plugins:           f.Plugins,
	}
	if c.Language, err = configLanguage(f.Language, "language"); err != nil {
		return nil, err
	}
	if c.Language == "" {
		c.Language = "en"
	}
	if utf8.RuneCountInString(c.ReportPrivacyNote) > 500 {
		return nil, errors.New("config: key \"report_privacy_note\": exceeds 500 characters")
	}
	if _, err := report.NewTracker(c.ReportDSN); err != nil {
		return nil, errors.New("config: key \"report_dsn\": expected an HTTPS Sentry DSN")
	}
	c.AgentUpdates, c.AgentInstallations, err = agentUpdateConfig(f.AgentUpdates, c.Adapters)
	if err != nil {
		return nil, err
	}
	for name, policy := range c.AgentInstallations {
		// Until the managed launch path is integrated, never silently fall
		// back to an external command after accepting a managed selection.
		if policy.Installation == agentupdate.Managed {
			return nil, fmt.Errorf("config: key %q: managed installation is not supported by this binary yet", "adapters."+name+".installation")
		}
	}
	if c.Agent == "" && len(c.Adapters) == 1 {
		for name := range c.Adapters {
			c.Agent = name
		}
	}
	if c.Agent == "" && len(c.Adapters) > 1 {
		return nil, fmt.Errorf("config: key %q: name the default agent adapter; %q names %d", "agent", "adapters", len(c.Adapters))
	}
	if c.Agent != "" {
		if _, ok := c.Adapters[c.Agent]; !ok {
			return nil, fmt.Errorf("config: key %q: %q is not configured under %q", "agent", c.Agent, "adapters")
		}
	}
	c.AgentDefaults = map[string]AgentDefaults{}
	for name, section := range c.Adapters {
		var obj map[string]json.RawMessage
		if json.Unmarshal(section, &obj) != nil || obj == nil {
			continue
		}
		var defaults AgentDefaults
		found := false
		for _, field := range []struct {
			key  string
			dest *string
		}{{"model", &defaults.Model}, {"effort", &defaults.Effort}} {
			value, ok := obj[field.key]
			if !ok {
				continue
			}
			found = true
			if len(value) == 0 || value[0] != '"' || json.Unmarshal(value, field.dest) != nil {
				return nil, fmt.Errorf("config: key %q: not a string", "adapters."+name+"."+field.key)
			}
			*field.dest = strings.TrimSpace(*field.dest)
			delete(obj, field.key)
		}
		if found {
			c.AgentDefaults[name] = defaults
			c.Adapters[name], _ = json.Marshal(obj)
		}
	}
	if c.Owner == "" {
		return nil, missing("owner")
	}
	if c.Trigger == "" {
		return nil, missing("trigger")
	}
	idle := strings.TrimSpace(f.Idle)
	if idle == "" {
		return nil, missing("idle")
	}
	d, err := time.ParseDuration(idle)
	if err != nil || d <= 0 {
		return nil, fmt.Errorf("config: key %q: %q is not a positive duration such as \"30m\"", "idle", idle)
	}
	c.Idle = d
	if f.Resident < 0 {
		return nil, fmt.Errorf("config: key %q: %d is not a non-negative process count", "max_resident_agents", f.Resident)
	}
	c.MaxResidentAgents = f.Resident
	c.MachineAwayGrace = 30 * time.Second
	if f.MachineAwayGrace != "" {
		v, err := time.ParseDuration(f.MachineAwayGrace)
		if err != nil || v <= 0 || v > time.Hour {
			return nil, fmt.Errorf("config: machine_away_grace must be a positive duration no greater than 1h")
		}
		c.MachineAwayGrace = v
	}
	if c.HostInput && !c.HostTerminals {
		return nil, fmt.Errorf("config: key %q is true, which needs key %q to be true as well", "host_input", "host_terminals")
	}
	switch h := strings.TrimSpace(f.Holder); h {
	case "", HolderHost:
		c.Holder = HolderHost
	case HolderTmux:
		c.Holder = HolderTmux
	default:
		return nil, fmt.Errorf("config: key %q: %q is not a holder: say %q or %q", "holder", f.Holder, HolderHost, HolderTmux)
	}
	if f.InputIdle != "" {
		v := strings.TrimSpace(f.InputIdle)
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second || d%time.Second != 0 {
			return nil, fmt.Errorf("config: key %q: %q is not a whole number of seconds, at least one, such as \"5m\" or \"90s\"", "host_input_idle", v)
		}
		c.HostInputIdle = d
	}
	c.ContextBytes = 8192
	if f.Context != nil {
		if *f.Context <= 0 {
			return nil, fmt.Errorf("config: key %q: %d is not a positive number of bytes", "context_bytes", *f.Context)
		}
		c.ContextBytes = *f.Context
	}
	if s := f.TermSize; s != nil {
		for _, d := range []struct {
			key      string
			v        *int
			min, max int
			to       *int
		}{
			{"terminal_size.cols", s.Cols, MinTerminalCols, MaxTerminalCols, &c.TerminalCols},
			{"terminal_size.rows", s.Rows, MinTerminalRows, MaxTerminalRows, &c.TerminalRows},
		} {
			if d.v == nil {
				return nil, missing(d.key)
			}
			if *d.v < d.min || *d.v > d.max {
				return nil, fmt.Errorf("config: key %q: %d is outside %d to %d", d.key, *d.v, d.min, d.max)
			}
			*d.to = *d.v
		}
	}

	if f.Dashboard != nil {
		if c.Dashboard, err = dashboardSection(f.Dashboard); err != nil {
			return nil, err
		}
	}

	if c.Cleanup, err = cleanup(f.Cleanup); err != nil {
		return nil, err
	}
	if c.Repositories, err = repositories(f.Repositories); err != nil {
		return nil, err
	}
	if c.Machines, err = machineConfig(f.Machines, c.Adapters); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for i, s := range f.Scopes {
		key := fmt.Sprintf("scopes[%d]", i)
		sc := Scope{
			Key:     strings.TrimSpace(s.Key),
			Name:    strings.TrimSpace(s.Name),
			Client:  strings.TrimSpace(s.Client),
			Enabled: s.Enabled,
			Agent:   strings.TrimSpace(s.Agent),

			ArchiveWhenAsleep: s.ArchiveWhenAsleep,
			Model:             strings.TrimSpace(s.Model),
			Effort:            strings.TrimSpace(s.Effort),
			Calls:             strings.TrimSpace(s.Calls),
			Repo:              strings.TrimSpace(s.Repo),
		}
		if sc.Language, err = configLanguage(s.Language, key+".language"); err != nil {
			return nil, err
		}
		if sc.Repo != "" {
			if err := workspace.CheckAddress(sc.Repo); err != nil {
				return nil, fmt.Errorf("config: key %q: %v", key+".repo", err)
			}
		}
		switch sc.Calls {
		case "":
			sc.Calls = "conversation"
			if sc.Repo != "" {
				sc.Calls = "worker"
			}
		case "worker", "conversation":
		default:
			return nil, fmt.Errorf("config: key %q: expected \"worker\" or \"conversation\"", key+".calls")
		}
		sc.ProgressLogMode, err = activity.ResolveMode(s.ProgressLogMode, s.ProgressLogs, c.ProgressLogMode)
		if err != nil {
			return nil, fmt.Errorf("config: %s: %w", key, err)
		}
		sc.ProgressLogs = sc.ProgressLogMode != activity.Off
		if sc.Machines, err = machineReferences(s.Machines, c.Machines, key+".machines"); err != nil {
			return nil, err
		}
		if sc.Agent != "" {
			if _, ok := c.Adapters[sc.Agent]; !ok {
				return nil, fmt.Errorf("config: key %q: %q is not configured under %q", key+".agent", sc.Agent, "adapters")
			}
		}
		if sc.Fallback, err = workerFallback(s.Fallback, c.Adapters, key+".fallback"); err != nil {
			return nil, err
		}
		if sc.Key == "" {
			return nil, missing(key + ".key")
		}
		if seen[sc.Key] {
			return nil, fmt.Errorf("config: key %q: scope %q is listed twice", key+".key", sc.Key)
		}
		seen[sc.Key] = true
		if sc.Client == "" {
			return nil, missing(key + ".client")
		}
		if err := registry.ValidName(sc.Client); err != nil {
			return nil, fmt.Errorf("config: key %q: %v", key+".client", err)
		}
		if sv := s.Supervisor; sv != nil {
			sc.Supervisor = &Supervisor{Agent: strings.TrimSpace(sv.Agent), Model: strings.TrimSpace(sv.Model),
				Effort: strings.TrimSpace(sv.Effort), Instructions: strings.TrimSpace(sv.Instructions),
				Quiet: DefaultQuiet, OutputMax: DefaultOutputMax, ThreadsMax: DefaultThreadsMax,
				TurnsPerHour: DefaultTurnsPerHour, SendsPerHour: DefaultSendsPerHour, TokensPerDay: DefaultTokensPerDay,
				LoopCycles: DefaultLoopCycles, RemindersMax: DefaultRemindersMax, Conversations: true,
				ConversationsAtOnce: DefaultConversationsAtOnce, Autonomy: AutonomyPropose}
			sc.Supervisor.RequireMention = true
			sc.Supervisor.RequireMentionInThreads = true
			sc.Supervisor.IgnoreOtherMentions = true
			for _, b := range []struct {
				value *bool
				to    *bool
			}{
				{sv.RequireMention, &sc.Supervisor.RequireMention},
				{sv.RequireMentionInThreads, &sc.Supervisor.RequireMentionInThreads},
				{sv.RequireMentionInOwnThreads, &sc.Supervisor.RequireMentionInOwnThreads},
				{sv.IgnoreOtherMentions, &sc.Supervisor.IgnoreOtherMentions},
				{sv.PrivateThreads, &sc.Supervisor.PrivateThreads},
			} {
				if b.value != nil {
					*b.to = *b.value
				}
			}
			switch a := strings.TrimSpace(sv.Autonomy); a {
			case "":
			case AutonomyWatch, AutonomyPropose, AutonomyAct:
				sc.Supervisor.Autonomy = a
			default:
				return nil, fmt.Errorf("config: key %q: %q is not one of %q, %q and %q", key+".supervisor.autonomy", a, AutonomyWatch, AutonomyPropose, AutonomyAct)
			}
			if a := sc.Supervisor.Agent; a != "" {
				if err := registry.ValidName(a); err != nil {
					return nil, fmt.Errorf("config: key %q: %v", key+".supervisor.agent", err)
				}
			}
			if f := sv.Fallback; f != nil {
				fallback := &SupervisorFallback{Agent: strings.TrimSpace(f.Agent),
					Model: strings.TrimSpace(f.Model), Effort: strings.TrimSpace(f.Effort)}
				k := key + ".supervisor.fallback.agent"
				if fallback.Agent == "" {
					return nil, missing(k)
				}
				if err := registry.ValidName(fallback.Agent); err != nil {
					return nil, fmt.Errorf("config: key %q: %v", k, err)
				}
				if _, ok := c.Adapters[fallback.Agent]; !ok {
					return nil, fmt.Errorf("config: key %q: no configured agent adapter %q", k, fallback.Agent)
				}
				mainAgent := sc.Supervisor.Agent
				if mainAgent == "" {
					mainAgent = c.Agent
				}
				if fallback.Agent == mainAgent {
					return nil, fmt.Errorf("config: key %q: must differ from the supervisor's main agent", k)
				}
				sc.Supervisor.Fallback = fallback
			}
			if err := sv.windowPacing(sc.Supervisor, key+".supervisor"); err != nil {
				return nil, err
			}
			if q := strings.TrimSpace(sv.Quiet); q != "" {
				d, err := time.ParseDuration(q)
				if err != nil || d <= 0 {
					return nil, fmt.Errorf("config: key %q: %q is not a positive duration such as \"30s\"", key+".supervisor.quiet", q)
				}
				sc.Supervisor.Quiet = d
			}
			if e := strings.TrimSpace(sv.WakeEvery); e != "" {
				d, err := time.ParseDuration(e)
				if err != nil || d < 0 {
					return nil, fmt.Errorf("config: key %q: %q is not a duration such as \"10m\", or \"0\"", key+".supervisor.wake_every", e)
				}
				sc.Supervisor.WakeEvery = d
			}
			for _, n := range []struct {
				name string
				v    *int
				to   *int
			}{{"output_max", sv.OutputMax, &sc.Supervisor.OutputMax}, {"threads_max", sv.ThreadsMax, &sc.Supervisor.ThreadsMax},
				{"conversations_at_once", sv.AtOnce, &sc.Supervisor.ConversationsAtOnce}} {
				if n.v == nil {
					continue
				}
				if *n.v <= 0 {
					return nil, fmt.Errorf("config: key %q: %d is not a positive number", key+".supervisor."+n.name, *n.v)
				}
				*n.to = *n.v
			}
			for _, n := range []struct {
				name string
				v    *int
				to   *int
			}{{"turns_per_hour", sv.TurnsPerHour, &sc.Supervisor.TurnsPerHour}, {"sends_per_hour", sv.SendsPerHour, &sc.Supervisor.SendsPerHour},
				{"loop_cycles", sv.LoopCycles, &sc.Supervisor.LoopCycles}} {
				if n.v == nil {
					continue
				}
				if *n.v < 0 {
					return nil, fmt.Errorf("config: key %q: %d is not a number of 0 or more (0 turns the limit off)", key+".supervisor."+n.name, *n.v)
				}
				*n.to = *n.v
			}
			if v := sv.RemindersMax; v != nil {
				if *v < 0 {
					return nil, fmt.Errorf("config: key %q: %d is not a number of 0 or more (0: no reminder)", key+".supervisor.reminders_max", *v)
				}
				sc.Supervisor.RemindersMax = *v
			}
			if v := sv.Conversations; v != nil {
				sc.Supervisor.Conversations = *v
			}
			if v := sv.TokensPerDay; v != nil {
				if *v < 0 {
					return nil, fmt.Errorf("config: key %q: %d is not a number of 0 or more (0 turns the limit off)", key+".supervisor.tokens_per_day", *v)
				}
				sc.Supervisor.TokensPerDay = *v
			}
			// The entries are named by their keys, not their text, which
			// may hold a credential.
			forges := map[string]string{}
			for j, e := range sv.Repos {
				k := fmt.Sprintf("%s.supervisor.repos[%d]", key, j)
				if e == "" || strings.TrimSpace(e) != e || strings.ContainsAny(e, " \t\r\n") {
					return nil, fmt.Errorf("config: key %q: not a repository's address: it is empty or has spaces", k)
				}
				r := Repo{Address: e, Forge: ForgeName(e)}
				for i, had := range sc.Supervisor.Repos {
					if had.Address == e {
						return nil, fmt.Errorf("config: key %q: the same address as %s.supervisor.repos[%d]", k, key, i)
					}
				}
				if r.Forge != "" {
					f := strings.ToLower(r.Forge)
					if other, ok := forges[f]; ok {
						return nil, fmt.Errorf("config: key %q: the forge name %q, as %s has: the forge tools could not tell them apart", k, r.Forge, other)
					}
					forges[f] = k
				}
				sc.Supervisor.Repos = append(sc.Supervisor.Repos, r)
			}
			for j, l := range sv.TrustedAuthors {
				k := fmt.Sprintf("%s.supervisor.trusted_authors[%d]", key, j)
				if l == "" || strings.TrimSpace(l) != l || strings.ContainsAny(l, " \t\r\n/@") {
					return nil, fmt.Errorf("config: key %q: %q is not a login: it is empty or has spaces, a slash or an @", k, l)
				}
				sc.Supervisor.TrustedAuthors = append(sc.Supervisor.TrustedAuthors, l)
			}
			if err := sc.Supervisor.posts(sv, key+".supervisor"); err != nil {
				return nil, err
			}
			if v := sv.QuietHoursShare; v != nil {
				if *v < 0 || *v > 1 || sc.Supervisor.QuietHours == nil || sc.Supervisor.TokensPerDay == 0 {
					return nil, fmt.Errorf("config: key %q: requires a fraction from 0 to 1, quiet_hours and positive tokens_per_day", key+".supervisor.quiet_hours_share")
				}
				sc.Supervisor.QuietHoursShare = v
			}
			if len(sv.Workers) != 0 {
				if err := json.Unmarshal(sv.Workers, &sc.Supervisor.Workers); err != nil || sc.Supervisor.Workers < 0 {
					return nil, fmt.Errorf("config: key %q must be a non-negative integer", key+".supervisor.workers")
				}
			}
			bases := map[string]int{}
			for j, f := range sv.Files {
				k := fmt.Sprintf("%s.supervisor.files[%d]", key, j)
				if f == "" || strings.TrimSpace(f) != f || !filepath.IsAbs(f) {
					return nil, fmt.Errorf("config: key %q: %q is not an absolute path", k, f)
				}
				base := strings.ToLower(filepath.Base(f))
				if i, ok := bases[base]; ok {
					return nil, fmt.Errorf("config: key %q: %q has the base name of %s.supervisor.files[%d], %q: both would be docs/%s",
						k, f, key, i, sv.Files[i], filepath.Base(f))
				}
				bases[base] = j
				sc.Supervisor.Files = append(sc.Supervisor.Files, filepath.Clean(f))
			}
		}
		for j, e := range s.ShowIn {
			k := fmt.Sprintf("%s.show_in[%d]", key, j)
			client, channel, ok := strings.Cut(strings.TrimSpace(e), ":")
			if !ok || channel == "" || strings.TrimSpace(channel) != channel {
				return nil, fmt.Errorf("config: key %q: %q is not <client>:<channel>", k, e)
			}
			if err := registry.ValidName(client); err != nil {
				return nil, fmt.Errorf("config: key %q: %v", k, err)
			}
			entry := client + ":" + channel
			if client == sc.Client && channel == sc.Key {
				return nil, fmt.Errorf("config: key %q: %q is the scope's own channel", k, entry)
			}
			if slices.Contains(sc.ShowIn, entry) {
				return nil, fmt.Errorf("config: key %q: %q is listed twice", k, entry)
			}
			sc.ShowIn = append(sc.ShowIn, entry)
		}
		for j, f := range s.TrustFiles {
			k := fmt.Sprintf("%s.trust_files[%d]", key, j)
			f = strings.TrimSpace(f)
			if f == "" || strings.ContainsAny(f, " ()") {
				return nil, fmt.Errorf("config: key %q: %q is not a file name as the agent's start-up dialog writes it, a path with no space or parenthesis", k, f)
			}
			if slices.Contains(sc.TrustFiles, f) {
				return nil, fmt.Errorf("config: key %q: %q is listed twice", k, f)
			}
			sc.TrustFiles = append(sc.TrustFiles, f)
		}
		c.Scopes = append(c.Scopes, sc)
	}
	for _, section := range []struct {
		key string
		m   map[string][]byte
	}{{"drivers", c.Drivers}, {"adapters", c.Adapters}, {"forges", c.Forges}} {
		for name := range section.m {
			if err := registry.ValidName(name); err != nil {
				return nil, fmt.Errorf("config: key %q: %v", section.key+"."+name, err)
			}
		}
	}
	if f.People == nil {
		err = c.oldForm(f.Scopes)
	} else {
		err = c.people(*f.People, f.Scopes)
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// cleanup reads the "cleanup" section.
func cleanup(f *fileCleanup) (Cleanup, error) {
	c := Cleanup{TrashRetention: DefaultTrashRetention, CheckTimeout: DefaultCheckTimeout}
	if f == nil {
		return c, nil
	}
	for i, name := range f.UnreadableIgnore {
		key := fmt.Sprintf("cleanup.unreadable_ignore[%d]", i)
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\x00\n\r") {
			return c, fmt.Errorf("config: key %q: expected a nonempty exact Linux command name, without a path or surrounding whitespace", key)
		}
		c.UnreadableIgnore = append(c.UnreadableIgnore, name)
	}
	for i, p := range f.Disposable {
		key := fmt.Sprintf("cleanup.disposable[%d]", i)
		if p = strings.TrimSpace(p); strings.Trim(p, "/") == "" {
			return c, fmt.Errorf("config: key %q: a pattern may not be empty", key)
		}
		if _, err := path.Match(p, ""); err != nil {
			return c, fmt.Errorf("config: key %q: %q is not a pattern: %v", key, p, err)
		}
		c.Disposable = append(c.Disposable, p)
	}
	if r := strings.TrimSpace(f.TrashRetention); r != "" {
		d, err := time.ParseDuration(r)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("config: key %q: %q is not a positive duration such as \"168h\"", "cleanup.trash_retention", r)
		}
		c.TrashRetention = d
	}
	for i, r := range f.OtherRoots {
		key := fmt.Sprintf("cleanup.other_roots[%d]", i)
		if r = strings.TrimSpace(r); !filepath.IsAbs(r) {
			return c, fmt.Errorf("config: key %q: %q is not an absolute path", key, r)
		}
		c.OtherRoots = append(c.OtherRoots, filepath.Clean(r))
	}
	if f.CloseAsleep != nil {
		var value string
		if err := json.Unmarshal(f.CloseAsleep, &value); err != nil || string(f.CloseAsleep) == "null" {
			return c, fmt.Errorf("config: key %q: expected a positive Go duration string", "cleanup.close_asleep_after")
		}
		r := strings.TrimSpace(value)
		d, err := time.ParseDuration(r)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("config: key %q: %q is not a positive duration such as \"720h\"", "cleanup.close_asleep_after", r)
		}
		c.CloseAsleepAfter = d
	}
	if r := strings.TrimSpace(f.RemoveClosed); r != "" {
		d, err := time.ParseDuration(r)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("config: key %q: %q is not a positive duration such as \"720h\"", "cleanup.remove_closed_after", r)
		}
		c.RemoveClosedAfter = d
	}
	if r := strings.TrimSpace(f.CheckTimeout); r != "" {
		d, err := time.ParseDuration(r)
		if err != nil || d <= 0 {
			return c, fmt.Errorf("config: key %q: %q is not a positive duration such as \"10m\"", "cleanup.check_timeout", r)
		}
		c.CheckTimeout = d
	}
	return c, nil
}

// people reads the people, the owner and each scope's people.
func (c *Config) people(list []filePerson, scopes []fileScope) error {
	var ps []people.Person
	names, owners := map[string]bool{}, map[string]string{} // id → name
	for i, fp := range list {
		key := fmt.Sprintf("people[%d]", i)
		p := people.Person{Name: strings.TrimSpace(fp.Name), Automation: fp.Automation}
		var err error
		if p.Language, err = configLanguage(fp.Language, key+".language"); err != nil {
			return err
		}
		switch {
		case p.Name == "":
			return missing(key + ".name")
		case strings.Contains(p.Name, ":"):
			return fmt.Errorf("config: key %q: name %q has a colon; a name is a word, an id is <client>:<id>", key+".name", p.Name)
		case names[p.Name]:
			return fmt.Errorf("config: key %q: person %q is listed twice", key+".name", p.Name)
		}
		names[p.Name] = true
		for j, id := range fp.IDs {
			idKey := fmt.Sprintf("%s.ids[%d]", key, j)
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			client, raw, ok := people.Split(id)
			if !ok {
				return fmt.Errorf("config: key %q: %q is not an id of the form <client>:<id>", idKey, id)
			}
			if err := registry.ValidName(client); err != nil {
				return fmt.Errorf("config: key %q: %v", idKey, err)
			}
			if other, dup := owners[id]; dup {
				return fmt.Errorf("config: key %q: id %q is listed already, under %q", idKey, id, other)
			}
			owners[id] = p.Name
			p.IDs = append(p.IDs, id)
			c.ChatIDs = append(c.ChatIDs, ChatID{Key: idKey, Client: client, ID: raw})
		}
		ps = append(ps, p)
	}
	if c.Owner == "" {
		return missing("owner")
	}
	if !names[c.Owner] {
		return fmt.Errorf("config: key %q: %q is not the name of a person under \"people\"", "owner", c.Owner)
	}
	byScope := map[string][]string{}
	for i, s := range scopes {
		key := fmt.Sprintf("scopes[%d]", i)
		if len(s.Posters) > 0 {
			return fmt.Errorf("config: key %q: a config with \"people\" names who may post in %q, not their ids", key+".posters", key+".people")
		}
		for j, n := range s.People {
			if n = strings.TrimSpace(n); n == "" {
				continue
			}
			if !names[n] {
				return fmt.Errorf("config: key %q: %q is not the name of a person under \"people\"", fmt.Sprintf("%s.people[%d]", key, j), n)
			}
			c.Scopes[i].People = append(c.Scopes[i].People, n)
		}
		byScope[c.Scopes[i].Key] = c.Scopes[i].People
	}
	c.People = people.New(ps, c.Owner, byScope)
	return nil
}

// OldOwner is the name the owner of an old-form config gets.
const OldOwner = people.OldOwner

// oldForm converts a config without "people", whose owner and posters are
// raw ids, so that it allows exactly the authors it allowed before: the
// owner, whose id every driver compared, on every driver, and each poster
// on the scope's client, in that scope (design, section 5.5). A poster is
// named after its id, as "<client>/<id>": a client name has no "/", so no
// two ids get one name.
func (c *Config) oldForm(scopes []fileScope) error {
	c.OldForm = true
	raw := c.Owner
	if raw == "" {
		return missing("owner")
	}
	var drivers []string
	for name := range c.Drivers {
		drivers = append(drivers, name)
	}
	sort.Strings(drivers)
	owner := people.Person{Name: OldOwner}
	isOwner := map[string]bool{}
	for _, d := range drivers {
		id := people.Join(d, raw)
		owner.IDs = append(owner.IDs, id)
		c.ChatIDs = append(c.ChatIDs, ChatID{Key: "owner", Client: d, ID: raw})
		isOwner[id] = true
	}
	ps := []people.Person{owner}
	listed := map[string]bool{}
	byScope := map[string][]string{}
	for i, s := range scopes {
		key := fmt.Sprintf("scopes[%d]", i)
		if len(s.People) > 0 {
			return fmt.Errorf("config: key %q: names people, but the config has no \"people\"", key+".people")
		}
		sc := &c.Scopes[i]
		for j, p := range s.Posters {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			id := people.Join(sc.Client, p)
			if isOwner[id] {
				continue // the owner may act everywhere already
			}
			c.ChatIDs = append(c.ChatIDs, ChatID{Key: fmt.Sprintf("%s.posters[%d]", key, j), Client: sc.Client, ID: p})
			name := people.OldPoster(sc.Client, p)
			if !listed[id] {
				listed[id] = true
				ps = append(ps, people.Person{Name: name, IDs: []string{id}})
			}
			if !slices.Contains(sc.People, name) {
				sc.People = append(sc.People, name)
			}
		}
		byScope[sc.Key] = sc.People
	}
	c.Owner = OldOwner
	c.People = people.New(ps, c.Owner, byScope)
	return nil
}

// rejectNull refuses a null anywhere outside the opaque sections, since
// encoding/json would read it as the zero value instead of a wrong type.
// The "plugins" entries are read, nulls included, by internal/plugin.
func rejectNull(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return decodeError(err)
	}
	return walkNull("", v)
}

func walkNull(key string, v any) error {
	switch v := v.(type) {
	case nil:
		return fmt.Errorf("config: key %q must not be null", key)
	case map[string]any:
		for k, e := range v {
			if key == "" && (k == "drivers" || k == "adapters" || k == "forges" || k == "plugins") {
				if e == nil {
					return fmt.Errorf("config: key %q must not be null", k)
				}
				continue
			}
			sub := k
			if key != "" {
				sub = key + "." + k
			}
			// Language is decoded separately so a structured value is
			// refused at its exact entry, without exposing nested keys.
			if strings.EqualFold(k, "language") && (key == "" || languageParent(key)) && e != nil {
				continue
			}
			if err := walkNull(sub, e); err != nil {
				return err
			}
		}
	case []any:
		for i, e := range v {
			if err := walkNull(fmt.Sprintf("%s[%d]", key, i), e); err != nil {
				return err
			}
		}
	}
	return nil
}

// languageParent reports whether key is an entry of "people" or "scopes",
// whose "language" is decoded by configLanguage.
func languageParent(key string) bool {
	lower := strings.ToLower(key)
	return (strings.HasPrefix(lower, "people[") || strings.HasPrefix(lower, "scopes[")) && !strings.Contains(key, ".")
}

func missing(key string) error {
	return fmt.Errorf("config: missing required key %q", key)
}

func raw(m map[string]json.RawMessage) map[string][]byte {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		out[k] = []byte(v)
	}
	return out
}

func decodeError(err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return fmt.Errorf("config: key %q must be %s, not %s", te.Field, kindName(te.Type.Kind().String()), te.Value)
	}
	if msg, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("config: unknown key %s", msg)
	}
	var se *json.SyntaxError
	if errors.As(err, &se) {
		return fmt.Errorf("config: syntax error at byte %d: %v", se.Offset, err)
	}
	return fmt.Errorf("config: %v", err)
}

// workerFallback decodes a scope's "fallback" section, raw, the value of
// key: nil when absent. Every error names key or a key inside it.
func workerFallback(raw json.RawMessage, adapters map[string][]byte, key string) (*WorkerFallback, error) {
	if raw == nil {
		return nil, nil
	}
	var f struct {
		Agent  string `json:"agent"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) {
			k := key
			if te.Field != "" {
				k += "." + te.Field
			}
			return nil, fmt.Errorf("config: key %q must be %s, not %s", k, kindName(te.Type.Kind().String()), te.Value)
		}
		if msg, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return nil, fmt.Errorf("config: key %q: unknown key %s", key, msg)
		}
		return nil, fmt.Errorf("config: key %q: %v", key, err)
	}
	fb := &WorkerFallback{Agent: strings.TrimSpace(f.Agent), Model: strings.TrimSpace(f.Model), Effort: strings.TrimSpace(f.Effort)}
	if fb.Agent == "" {
		return nil, missing(key + ".agent")
	}
	if _, ok := adapters[fb.Agent]; !ok {
		return nil, fmt.Errorf("config: key %q: %q is not configured under %q", key+".agent", fb.Agent, "adapters")
	}
	return fb, nil
}

func kindName(k string) string {
	switch k {
	case "slice":
		return "a list"
	case "map", "struct":
		return "an object"
	case "bool":
		return "true or false"
	}
	return "a " + k
}

// dashboardSection reads the "dashboard" section: "listen" is the loopback
// listener and "web" the web listener. A section with "url", "tls_cert",
// "tls_key" or "proxy" directly in it is in the old form, one listener:
// with TLS or a proxy the web listener, otherwise the loopback listener.
func dashboardSection(d *fileDashboard) (*Dashboard, error) {
	trim := strings.TrimSpace
	old := trim(d.URL) != "" || trim(d.TLSCert) != "" || trim(d.TLSKey) != "" || trim(d.Proxy) != ""
	if old && d.Web != nil {
		return nil, errors.New(`config: key "dashboard.web": not with "url", "tls_cert", "tls_key" or "proxy" directly in "dashboard", the one-listener form: move them into "dashboard.web"`)
	}
	out := &Dashboard{OldForm: old}
	web := func(w fileWeb, key string) (*DashboardWeb, error) {
		x := &DashboardWeb{Listen: trim(w.Listen), URL: trim(w.URL), TLSCert: trim(w.TLSCert), TLSKey: trim(w.TLSKey),
			Proxy: trim(w.Proxy), Key: key}
		if (x.TLSCert == "") != (x.TLSKey == "") {
			return nil, fmt.Errorf("config: keys %q and %q go together: give both or neither", key+"tls_cert", key+"tls_key")
		}
		return x, nil
	}
	var err error
	switch {
	case old && (trim(d.TLSCert) != "" || trim(d.TLSKey) != "" || trim(d.Proxy) != ""):
		out.Web, err = web(fileWeb{Listen: d.Listen, URL: d.URL, TLSCert: d.TLSCert, TLSKey: d.TLSKey, Proxy: d.Proxy}, "dashboard.")
	case old:
		out.Local = &DashboardLocal{Listen: trim(d.Listen), URL: trim(d.URL)}
	default:
		if d.Web == nil || trim(d.Listen) != "" {
			out.Local = &DashboardLocal{Listen: trim(d.Listen)}
		}
		if d.Web != nil {
			if out.Web, err = web(*d.Web, "dashboard.web."); err == nil && out.Web.Listen == "" {
				err = errors.New(`config: key "dashboard.web.listen": missing: name the address the web listener listens on`)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// posts reads the keys of what the daemon does with the supervisor's posts
// from sv, under key.
func (s *Supervisor) posts(sv *fileSupervisor, key string) error {
	s.Report, s.ReportEvery, s.Mention = ReportEvery, DefaultReportEvery, MentionNamed
	switch r := strings.TrimSpace(sv.Report); r {
	case "":
	case ReportEvery, ReportNeeded, ReportDigest:
		s.Report = r
	default:
		return fmt.Errorf("config: key %q: %q is not one of \"every\", \"needed\" and \"digest\"", key+".report", sv.Report)
	}
	if e := strings.TrimSpace(sv.ReportEvery); e != "" {
		d, err := time.ParseDuration(e)
		if err != nil || d <= 0 {
			return fmt.Errorf("config: key %q: %q is not a positive duration such as \"1h\"", key+".report_every", sv.ReportEvery)
		}
		s.ReportEvery = d
	}
	switch m := strings.TrimSpace(sv.Mention); m {
	case "":
	case MentionNamed, MentionNever:
		s.Mention = m
	default:
		return fmt.Errorf("config: key %q: %q is not one of \"named\" and \"never\"", key+".mention", sv.Mention)
	}
	q := sv.QuietHours
	if q == nil {
		return nil
	}
	qh := &QuietHours{Zone: time.Local}
	for _, t := range []struct {
		name, v string
		to      *int
	}{{"from", q.From, &qh.From}, {"to", q.To, &qh.To}} {
		m, ok := clockTime(strings.TrimSpace(t.v))
		if !ok {
			return fmt.Errorf("config: key %q: %q is not a time of day such as \"22:00\"", key+".quiet_hours."+t.name, t.v)
		}
		*t.to = m
	}
	if qh.From == qh.To {
		return fmt.Errorf("config: key %q: it is the same time as %q; quiet hours need a span", key+".quiet_hours.to", key+".quiet_hours.from")
	}
	if z := strings.TrimSpace(q.Zone); z != "" {
		loc, err := time.LoadLocation(z)
		if err != nil {
			return fmt.Errorf("config: key %q: %q is not a time zone name such as \"Asia/Tokyo\"", key+".quiet_hours.zone", q.Zone)
		}
		qh.Zone = loc
	}
	s.QuietHours = qh
	return nil
}

// clockTime reads "HH:MM", 00:00 to 23:59, as minutes after midnight.
func clockTime(v string) (int, bool) {
	if len(v) != 5 || v[2] != ':' {
		return 0, false
	}
	h, err1 := strconv.Atoi(v[:2])
	m, err2 := strconv.Atoi(v[3:])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 || v[0] == '+' || v[0] == '-' || v[3] == '+' || v[3] == '-' {
		return 0, false
	}
	return h*60 + m, true
}
