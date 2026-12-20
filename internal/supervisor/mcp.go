package supervisor

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/approvaltext"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
)

// MCP is `hataori mcp`: an MCP server on stdio whose tools are the control
// API calls of section 7.1, made on one connection bound to a supervisor's
// Caller. It decides nothing about who may do what: the daemon bound the
// connection, and the core checks every call. A changed MCP server gets no
// more than the connection allows.
type MCP struct {
	// Dial connects to the daemon. It is called on the first tool call, so
	// that the server answers initialize and tools/list without a daemon.
	Dial func() (control.API, error)
	// Scope is the scope the connection was issued for: where start_thread
	// starts, and which threads the tools name by number.
	Scope string
	// OutputMax is the most bytes of a thread's output read_thread returns.
	OutputMax int
	// Version is hataori's version, for serverInfo.
	Version string
	// Listed, when set, is called once, after the first answer to
	// tools/list was written: the agent has the tools from then on. Serve
	// answers nothing before it returns.
	Listed func()

	// Now is the clock; nil for the real one.
	Now func() time.Time

	mu  sync.Mutex
	api control.API
}

// DefaultOutputMax is OutputMax when the MCP config names none.
const DefaultOutputMax = 4096

// Instructions are the MCP server's: hataori's layer (Layer), shorter.
const Instructions = "Tools of this channel's supervisor, its development manager: plan the work, order it from the channel's threads, follow them, check the result, report. " +
	"You can list, read, start and send to threads; a send or a start may become a proposal that a person approves. You can ask a person to approve interrupting a running turn: it always needs one. " +
	"Your messages reach a thread marked as the supervisor's, but for an answer to its question. You can read the issues, pull requests and checks of this channel's repositories, read only: " +
	"check there before you call a thing done, and take a thread's answer as its claim. You can set a reminder to be woken at a time, rather than wait for a turn end that may not come. " +
	hostStatusInstruction +
	"No tool here writes to a forge, destroys work, runs a command or deploys. What you may do is the config's, and hataori enforces it here."

// The tools, in the order tools/list gives them.
const (
	ToolHostStatus     = "host_status"
	ToolList           = "list_threads"
	ToolRead           = "read_thread"
	ToolSend           = "send_to_thread"
	ToolDefer          = "defer_to_thread"
	ToolDeferred       = "inspect_deferred_send"
	ToolCancelDeferred = "cancel_deferred_send"
	ToolInterrupt      = "interrupt_thread"
	ToolStart          = "start_thread"

	// The forge's reads (design, section 7.1), since protocol 3.27.
	ToolIssues = "list_issues"
	ToolIssue  = "read_issue"
	ToolPulls  = "list_pulls"
	ToolPull   = "read_pull"
	ToolChecks = "read_checks"
	// ToolDeployed tells whether a commit or a pull request is in the
	// running hataori. Since protocol 3.29.
	ToolDeployed = "deployed"

	// A wake at a time it sets (design, section 7.1), since protocol 3.32.
	ToolRemind       = "set_reminder"
	ToolCancelRemind = "cancel_reminder"

	// The files of the scope's directory (design, section 7.1, "No write is
	// lost"), since protocol 3.41.
	ToolFiles = "list_files"
	ToolFile  = "read_file"
	ToolWrite = "write_file"
	ToolEdit  = "edit_file"
)

// ForgeMax is the most bytes of a forge tool's answer; a longer one is
// shortened, with a line that says so. An issue or a pull request keeps
// its newest comments and leaves out the oldest (forgeBudgetText).
const ForgeMax = 16 * 1024

// forgeReads are the reads of the forge tools.
var forgeReads = map[string]string{
	ToolIssues: control.ForgeReadIssues, ToolIssue: control.ForgeReadIssue, ToolPulls: control.ForgeReadPulls,
	ToolPull: control.ForgeReadPull, ToolChecks: control.ForgeReadChecks, ToolDeployed: control.ForgeReadDeployed,
}

// protocols are the MCP versions the server speaks, newest first.
var protocols = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes.
const (
	parseError     = -32700
	methodNotFound = -32601
	invalidParams  = -32602
)

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// sessionNote is what read_thread's description says it shows of a thread's
// current session, and listSessionNote what list_threads's says (#2159).
const (
	sessionNote     = " the agent, model and effort of its current session,"
	listSessionNote = " its repository," + sessionNote
)

// listMarkedNote ends list_threads's description (#2249).
const listMarkedNote = " A thread that text from outside marks is listed by number, state and kind alone."

// readPartsNote ends read_file's description (#2147).
const readPartsNote = " One call reads at most 64 KB: of a longer file it reads a part, without the version, and says the offset to read the next part from, and the fingerprint of the whole text: when two parts name different ones, the file changed between them, so read it again from offset 0."

var number = map[string]any{"type": "integer", "description": "the thread's number, as list_threads shows it"}

// The states list_threads takes, and how long ago an asleep thread changed
// last that it still lists as open.
const (
	listOpen   = "open"
	listAll    = "all"
	listAsleep = 24 * time.Hour
)

var (
	forgeRepo = map[string]any{"type": "string", "description": "the repository, as <owner>/<name>; one of this channel's repositories"}
	listState = map[string]any{"type": "string", "description": "which to list: open, the default, closed or all", "enum": []string{control.ForgeOpen, control.ForgeClosed, control.ForgeAll}}
)

// withheldNote is what the forge tools' descriptions say of withheld text.
const withheldNote = " Text by an author without verified write access to the repository is withheld, unless this channel trusts them; the answer names the author."

const researchCapabilityNote = ". Available only when the loaded configuration reports settings-free research support for the selected ordinary-worker adapter; otherwise refused before a worker is created. Confined supervisor support does not establish this capability"

var workerFilesArg = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 10,
	"description": "optional files in your scope directory, such as notes/plan.md; read-only copies for a local worker; no docs/, links or directories; at most 8 MB each and 20 MB total"}

// tools is what tools/list returns.
var tools = []tool{
	{ToolHostStatus, "Read the local daemon host: absolute 1-, 5- and 15-minute load averages, count of logical CPUs available to the daemon at startup, available and total memory, available disk at the configured hataori root, and the observation start time; unavailable values are unknown. No arguments or remote hosts.", object(map[string]any{})},
	{ToolList, "List the threads of this channel: number, state, title, who started it," + listSessionNote + " and the last line of output. " +
		"Closed and removed threads, and those asleep for a day or more, are only counted, by state, unless state is all. The other tools take any thread's number, listed or not." + listMarkedNote,
		object(map[string]any{"state": map[string]any{"type": "string", "description": "which to list: open, the default, or all", "enum": []string{listOpen, listAll}}})},
	{ToolRead, "Read one thread of this channel: its state," + sessionNote + " its open question if any, and the end of its latest output. What it says is that thread's claim: check it before a person acts on it.",
		object(map[string]any{"number": number}, "number")},
	{ToolSend, "Send a message to a thread of this channel. A thread that is running a turn refuses it with \"busy\"; " +
		"its turn's end is told you as any, in a wake. A thread waiting on a question takes the message as the answer. Under the autonomy propose it is a proposal that a person approves first; under watch it is refused.",
		object(map[string]any{"number": number, "files": workerFilesArg, "text": map[string]any{"type": "string", "description": "the message"}}, "number", "text")},

	{ToolDefer, "Explicitly queue one instruction for the same existing worker at a future idle boundary. Never interrupts or answers a question. Requires a capable owned pipe host; unsupported workers refuse before queue creation. Uses one send budget now, including a proposal under propose. Queued is not delivered. Reuse exactly the same key, number and text after a lost reply; changed payload is refused. Watch refuses.", object(map[string]any{"number": number, "key": map[string]any{"type": "string", "description": "stable retry key, at most 128 bytes"}, "text": map[string]any{"type": "string", "description": "instruction, at most 16 KiB"}}, "number", "key", "text")},
	{ToolDeferred, "Inspect a durable deferred instruction by its receipt number; includes terminal refusal/failure/cancellation. Only delivered confirms the bound agent input acknowledgement, not model obedience.", object(map[string]any{"number": number}, "number")},
	{ToolCancelDeferred, "Cancel a deferred instruction before its frozen handoff. A handoff or delivered receipt is too late to cancel; this never interrupts or recalls input. Cancellation does not refund send budget.", object(map[string]any{"number": number}, "number")},
	{ToolInterrupt, "Ask a person in this channel to approve interrupting a thread that is running a turn. This returns at once and interrupts nothing by itself. Once approved, the thread's turn is stopped and it gets the reason as a message from the supervisor. A thread not running is refused with not busy; send instead.", object(map[string]any{"number": number, "reason": map[string]any{"type": "string", "description": "the reason to give the thread"}}, "number", "reason")},
	{ToolStart, "Start a new thread in this channel, with its own workspace cloned from one of the channel's repositories: to do work, or to look something up that your tools do not show. Under the autonomy propose it is a proposal that a person approves first; under watch it is refused.",
		object(map[string]any{
			"repo":    map[string]any{"type": "string", "description": "the repository to clone"},
			"machine": map[string]any{"type": "string", "description": "optional configured eligible machine key; refuses without fallback"},
			"files":   workerFilesArg,
			"text":    map[string]any{"type": "string", "description": "the first message; its first line becomes the title"},
			"agent":   map[string]any{"type": "string", "description": "the coding agent the thread runs, one of those your instructions list for this channel; leave out for the channel's default. Name a model that agent runs, or leave model out"},
			"model":   map[string]any{"type": "string", "description": "the model; leave out for the channel's default"},
			"effort":  map[string]any{"type": "string", "description": "the effort; leave out for the channel's default", "enum": control.Efforts},
			"research": map[string]any{"type": "boolean", "description": "true for a thread that only reads, to look something up: it starts without the repository's own settings and hooks, so that no dialog about them blocks it; " +
				"never for a thread that changes anything" + researchCapabilityNote},
		}, "repo", "text")},
	{ToolIssues, "List the issues of one of this channel's repositories on its forge, read only: number, state, title, author, labels, assignees, last change." + withheldNote,
		object(map[string]any{"repo": forgeRepo, "state": listState}, "repo")},
	{ToolIssue, "Read one issue of one of this channel's repositories on its forge, read only, with its comments." + withheldNote,
		object(map[string]any{"repo": forgeRepo, "number": map[string]any{"type": "integer", "description": "the issue's number"}}, "repo", "number")},
	{ToolPulls, "List the pull requests of one of this channel's repositories on its forge, read only: number, state, draft, title, branch, author, last change." + withheldNote,
		object(map[string]any{"repo": forgeRepo, "state": listState}, "repo")},
	{ToolPull, "Read one pull request of one of this channel's repositories on its forge, read only: its reviews, comments, changed files, merge state, merge commit and the checks of its head. No CI log is read." + withheldNote,
		object(map[string]any{"repo": forgeRepo, "number": map[string]any{"type": "integer", "description": "the pull request's number"}}, "repo", "number")},
	{ToolChecks, "Read the checks and commit statuses of a branch, a tag or a commit of one of this channel's repositories on its forge, read only: name, state, conclusion, address. No CI log is read.",
		object(map[string]any{"repo": forgeRepo, "ref": map[string]any{"type": "string", "description": "the branch, tag or commit"}}, "repo", "ref")},
	{ToolDeployed, "Tell whether a pull request, or a commit, of one of this channel's repositories is in the running hataori: " +
		"the commit the running daemon was built from, and whether the pull request's merge commit, or the commit, is that commit or an ancestor of it, as the forge compares them. " +
		"Use it when asked whether a change is in production or deployed; it answers from the build and the forge, read only, and says why when it cannot tell. Give number or commit.",
		object(map[string]any{"repo": forgeRepo, "number": map[string]any{"type": "integer", "description": "the pull request's number"},
			"commit": map[string]any{"type": "string", "description": "a commit, 7 to 40 hexadecimal digits, instead of a pull request"}}, "repo")},
	{ToolRemind, "Set a reminder: you are woken once at a time, from 5 minutes to 7 days ahead, with the note you give, also when nothing happened in the channel. " +
		"Give minutes or at, one of them. It returns the reminder's number; each wake ends with the open ones. It counts as one send of your budget.",
		object(map[string]any{
			"minutes": map[string]any{"type": "integer", "description": "how many minutes from now"},
			"at":      map[string]any{"type": "string", "description": "or when, in RFC 3339 with its zone, such as 2026-01-02T15:04:00+09:00"},
			"note":    map[string]any{"type": "string", "description": "what to look at then; at most 1024 bytes"},
		}, "note")},
	{ToolCancelRemind, "Cancel an open reminder of this channel by its number: it wakes you no more.",
		object(map[string]any{"number": map[string]any{"type": "integer", "description": "the reminder's number"}}, "number")},
	{ToolFiles, "List the files of your directory, those of docs/ too: path and size.", object(map[string]any{})},
	{ToolFile, "Read one file of your directory, with its version, which a write that replaces the file needs." + readPartsNote,
		object(map[string]any{"path": filePathArg,
			"offset": map[string]any{"type": "integer", "description": "the byte to start reading at, as the part before it says; 0, the start, when left out"}}, "path")},
	{ToolWrite, "Write one file of your directory, the whole of it: a new one, or, with the version you read, in the place of the one that is there. " +
		"When the file is no longer of that version, or is there already, nothing is written, and the answer shows what is there now, with its version: put your change into that, and write it. " +
		"To change a part, edit instead. You cannot write in docs/, nor a name that starts with a dot, and nothing removes a file.",
		object(map[string]any{"path": filePathArg,
			"text":    map[string]any{"type": "string", "description": "the whole text of the file"},
			"version": map[string]any{"type": "string", "description": "the version of the file that this replaces, as it was given with the file's text; leave out for a new file"},
		}, "path", "text")},
	{ToolEdit, "Change one part of a file of your directory: the passage must be in the file exactly once, as it is now, and is replaced; the rest stays as it is, also what another conversation of yours wrote meanwhile. " +
		"When the passage is not there, or more than once, nothing is written, and the answer shows what is there now.",
		object(map[string]any{"path": filePathArg,
			"old": map[string]any{"type": "string", "description": "the passage to replace, exactly as it is in the file, long enough to be there only once"},
			"new": map[string]any{"type": "string", "description": "what stands there instead; empty to take the passage out"},
		}, "path", "old", "new")},
	workTool,
}

// Serve answers MCP requests read from r, one JSON-RPC message per line,
// writing to w, until r ends or ctx is done.
func (m *MCP) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	enc := json.NewEncoder(w)
	listed := false // the agent was given the tools
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			if err := enc.Encode(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{parseError, "not a JSON-RPC message"}}); err != nil {
				return err
			}
			continue
		}
		if len(msg.ID) == 0 || msg.Method == "" {
			continue // a notification, or a response to nothing we asked
		}
		result, rerr := m.handle(ctx, msg)
		if err := enc.Encode(rpcResponse{JSONRPC: "2.0", ID: msg.ID, Result: result, Error: rerr}); err != nil {
			return err
		}
		if msg.Method == "tools/list" && rerr == nil && !listed {
			listed = true
			if m.Listed != nil {
				m.Listed()
			}
		}
	}
	return sc.Err()
}

func (m *MCP) handle(ctx context.Context, msg rpcMessage) (any, *rpcError) {
	switch msg.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(msg.Params, &p)
		version := protocols[0]
		for _, v := range protocols {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "hataori", "version": m.Version},
			"instructions":    Instructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{invalidParams, "bad tools/call parameters"}
		}
		text, err := m.call(ctx, p.Name, p.Arguments)
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(text, false), nil
	}
	return nil, &rpcError{methodNotFound, "method not found: " + msg.Method}
}

func toolResult(text string, isError bool) map[string]any {
	r := map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
	if isError {
		r["isError"] = true
	}
	return r
}

// connect returns the daemon's API, dialing it the first time.
func (m *MCP) connect() (control.API, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.api != nil {
		return m.api, nil
	}
	api, err := m.Dial()
	if err != nil {
		return nil, fmt.Errorf("cannot reach hataori: %v", err)
	}
	m.api = api
	return api, nil
}

// call runs one tool and returns its answer, or an error whose text names
// the reason for the model.
func (m *MCP) call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if name == ToolHostStatus {
		return m.hostStatus(ctx, raw)
	}
	if name == ToolWork {
		return m.work(ctx, raw)
	}
	var a struct {
		Number  *int64   `json:"number"`
		Key     string   `json:"key"`
		Text    string   `json:"text"`
		Reason  string   `json:"reason"`
		Repo    string   `json:"repo"`
		Machine string   `json:"machine"`
		Agent   string   `json:"agent"`
		Model   string   `json:"model"`
		Effort  string   `json:"effort"`
		State   string   `json:"state"`
		Ref     string   `json:"ref"`
		Commit  string   `json:"commit"`
		Files   []string `json:"files"`

		Minutes *int64 `json:"minutes"`
		At      string `json:"at"`

		Research bool   `json:"research"`
		Note     string `json:"note"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", fmt.Errorf("bad arguments: %v", err)
		}
	}
	if op, ok := fileOps[name]; ok {
		return m.file(ctx, op, raw)
	}
	read, isForge := forgeReads[name]
	switch name {
	case ToolList, ToolRead, ToolSend, ToolInterrupt, ToolStart, ToolRemind, ToolCancelRemind, ToolDefer, ToolDeferred, ToolCancelDeferred:
	default:
		if !isForge {
			return "", fmt.Errorf("no tool %q", name)
		}
	}
	api, err := m.connect()
	if err != nil {
		return "", err
	}
	if isForge {
		if strings.TrimSpace(a.Repo) == "" {
			return "", errors.New("bad arguments: repo is required")
		}
		r := control.ForgeRequest{Repo: a.Repo, Read: read, State: a.State, Ref: a.Ref}
		if read == control.ForgeReadDeployed {
			r.Ref = a.Commit
			if (a.Number == nil) == (strings.TrimSpace(a.Commit) == "") {
				return "", errors.New("bad arguments: give number or commit, one of them")
			}
		}
		if a.Number != nil {
			r.Number = int(*a.Number)
		}
		ans, err := api.Forge(ctx, r)
		if err != nil {
			return "", errors.New(cut(reason(err).Error(), ForgeMax))
		}
		return forgeBudgetText(ans, r, ForgeMax), nil
	}

	switch name {
	case ToolDefer, ToolDeferred, ToolCancelDeferred:
		if a.Number == nil || *a.Number <= 0 {
			return "", errors.New("bad arguments: number is required")
		}
		r := control.DeferredSendRequest{Action: "inspect", Number: *a.Number}
		if name == ToolDefer {
			if a.Key == "" || len(a.Key) > 128 || strings.TrimSpace(a.Text) == "" || len(a.Text) > 16*1024 {
				return "", errors.New("bad arguments: stable key and text are required (128-byte key, 16 KiB text maximum)")
			}
			r = control.DeferredSendRequest{Action: "queue", Target: control.ThreadID(*a.Number), Key: a.Key, Text: a.Text}
		}
		if name == ToolCancelDeferred {
			r.Action = "cancel"
		}
		got, e := api.DeferredSend(ctx, r)
		if e != nil {
			if name == ToolDefer {
				return "", deferReason(e)
			}
			return "", reason(e)
		}
		out, e := json.Marshal(got)
		return string(out), e
	case ToolList:
		if a.State != "" && a.State != listOpen && a.State != listAll {
			return "", errors.New("bad arguments: state is open or all")
		}
		ts, err := api.Threads(ctx, control.Filter{Scope: m.Scope})
		if err != nil {
			return "", reason(err)
		}
		l := lister{ctx: ctx, scope: m.Scope, revision: listings.Add(1)}
		if a.State == listAll {
			return l.listing(ts), nil
		}
		now := time.Now
		if m.Now != nil {
			now = m.Now
		}
		return l.openListing(ts, now()), nil
	case ToolRemind:
		r := control.RemindRequest{Note: a.Note}
		if (a.Minutes == nil) == (strings.TrimSpace(a.At) == "") {
			return "", errors.New("bad arguments: give minutes or at, one of them")
		}
		if a.Minutes != nil {
			if *a.Minutes < 1 {
				return "", errors.New("bad arguments: minutes is from 5 to 10080, 7 days")
			}
			r.Delay = min(*a.Minutes, math.MaxInt64/60) * 60
		} else {
			at, err := time.Parse(time.RFC3339, strings.TrimSpace(a.At))
			if err != nil {
				return "", errors.New("bad arguments: at is a time in RFC 3339 with its zone, such as 2026-01-02T15:04:00+09:00")
			}
			r.At = &at
		}
		ans, err := api.Remind(ctx, r)
		if err != nil {
			return "", reason(err)
		}
		return fmt.Sprintf("Reminder %d is set for %s.", ans.Number, ans.At.Format(time.RFC3339)), nil
	case ToolCancelRemind:
		if a.Number == nil || *a.Number <= 0 {
			return "", errors.New("bad arguments: number is required")
		}
		ans, err := api.Remind(ctx, control.RemindRequest{Cancel: *a.Number})
		if err != nil {
			return "", reason(err)
		}
		return fmt.Sprintf("Reminder %d is cancelled.", ans.Number), nil
	case ToolStart:
		if a.Repo == "" || strings.TrimSpace(a.Text) == "" {
			return "", errors.New("bad arguments: repo and text are required")
		}
		id, err := api.Start(ctx, control.StartRequest{Machine: a.Machine, Key: newKey(), Scope: m.Scope, Repo: a.Repo,
			Input: control.Input{Text: a.Text, ScopeFiles: a.Files}, Agent: a.Agent, Model: a.Model, Effort: a.Effort, Research: a.Research})
		if p := proposed(err); p != nil {
			return fmt.Sprintf("Proposed as proposal %d: nothing is started until a person in this channel approves it in your thread. "+
				"A wake tells you whether it was approved and what came of it.", p.Number), nil
		}
		if err != nil {
			return "", reason(err)
		}
		return fmt.Sprintf("Started thread #%d.", id), nil
	}
	if a.Number == nil {
		return "", errors.New("bad arguments: number is required")
	}
	id, err := m.find(ctx, api, *a.Number)
	if err != nil {
		return "", err
	}
	if name == ToolRead {
		d, err := api.Thread(ctx, id, m.outputMax()+1, 0)
		if err != nil {
			return "", reason(err)
		}
		return detail(d, m.outputMax()), nil
	}
	if name == ToolInterrupt {
		if strings.TrimSpace(a.Reason) == "" {
			return "", errors.New("bad arguments: reason is required")
		}
		// Checked here too so that a refused reason is not reported as
		// "not busy" below; core still checks it as the authority.
		if err := approvaltext.Validate(a.Reason); err != nil {
			return "", fmt.Errorf("bad arguments: reason: %v", err)
		}
		if _, err := api.AskInterrupt(ctx, id, newKey(), a.Reason); err != nil {
			if errors.Is(err, session.ErrRefused) {
				return "", fmt.Errorf("not busy: %v", err)
			}
			return "", reason(err)
		}
		return "asked a person: nothing is interrupted until a person in this channel approves it. An approved interrupt ends the worker's turn, and that turn end wakes the supervisor as any other; a refusal or an approval after the turn ended is said in the supervisor's chat thread. Each decision is in your next wake.", nil
	}
	if strings.TrimSpace(a.Text) == "" {
		return "", errors.New("bad arguments: text is required")
	}
	// Refuse is all this caller can ask for; the daemon would refuse
	// anything else the same way.
	err = api.Send(ctx, id, newKey(), control.Input{Text: a.Text, ScopeFiles: a.Files}, control.Refuse)
	if p := proposed(err); p != nil {
		return fmt.Sprintf("Proposed as proposal %d: nothing is sent to thread #%d until a person in this channel approves it in your thread. "+
			"A wake tells you whether it was approved and what came of it; a thread busy by then is not given it.", p.Number, *a.Number), nil
	}
	if err != nil {
		return "", reason(err)
	}
	return fmt.Sprintf("Sent to thread #%d.", *a.Number), nil
}

// proposed returns the proposal err is, if it is one: the call was not
// made, and waits for a person's decision.
func proposed(err error) *control.Proposed {
	var p *control.Proposed
	if errors.As(err, &p) {
		return p
	}
	return nil
}

func (m *MCP) outputMax() int {
	if m.OutputMax > 0 {
		return m.OutputMax
	}
	return DefaultOutputMax
}

// find returns the thread of the scope with number n. A number below 1
// names no thread, and is not looked up: a filter's 0 means any thread.
func (m *MCP) find(ctx context.Context, api control.API, n int64) (control.ThreadID, error) {
	id := control.ThreadID(n)
	if n > 0 {
		ts, err := api.Threads(ctx, control.Filter{Scope: m.Scope, Thread: id})
		if err != nil && !errors.Is(err, control.ErrForbidden) { // forbidden: the scope is not readable; another scope's number reads as none
			return 0, reason(err)
		}
		if slices.ContainsFunc(ts, func(t control.ThreadInfo) bool { return t.ID == id }) {
			return id, nil
		}
	}
	return 0, fmt.Errorf("not in this scope: no thread #%d in this channel", n)
}

// reason turns an error of the control API into what the model reads:
// first the reason, as one of "busy", "not in this scope" and "not
// allowed", then the details.
func reason(err error) error {
	switch {
	case errors.Is(err, core.ErrBusy):
		return fmt.Errorf("busy: the thread is running a turn; nothing was sent. You are told when the turn ends")
	case errors.Is(err, core.ErrNotFound):
		return fmt.Errorf("not in this scope: no such thread in this channel")
	case errors.Is(err, control.ErrForbidden):
		return fmt.Errorf("not allowed: %v", err)
	case errors.Is(err, core.ErrDisabled):
		return fmt.Errorf("not allowed: the channel is not enabled")
	case errors.Is(err, control.ErrNotSupported):
		return fmt.Errorf("not allowed: hataori does not answer this here: %v", err)
	}
	return fmt.Errorf("failed: %v", err)
}

// deferReason is reason for defer_to_thread. Deferring is meant for a
// running worker, so its busy refusals say what really refused it: an
// instruction already pending, or the worker's state. No turn's end is
// announced for either.
func deferReason(err error) error {
	b, ok := core.DeferredBusyOf(err)
	switch {
	case !ok:
		return reason(err)
	case b.Number > 0:
		return fmt.Errorf("busy: the thread already has deferred instruction %d pending; nothing was queued. Wait until that instruction ends (%s shows it), or cancel it with %s", b.Number, ToolDeferred, ToolCancelDeferred)
	case b.Pending:
		return fmt.Errorf("busy: the thread already has another caller's deferred instruction pending; nothing was queued. Wait until that instruction ends")
	}
	return fmt.Errorf("busy: the thread is %s, neither running nor idle; nothing was queued", b.State)
}

func newKey() string {
	var b [16]byte
	rand.Read(b[:])
	return "supervisor-" + hex.EncodeToString(b[:])
}

// lister lists the threads of one Threads call of scope: one snapshot.
type lister struct {
	ctx      context.Context
	scope    string
	revision uint64
}

// listing lists every thread of ts.
func (l lister) listing(ts []control.ThreadInfo) string {
	if len(ts) == 0 {
		return "No threads in this channel."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d threads in this channel:\n", len(ts))
	l.listThreads(&b, ts)
	return b.String()
}

// openListing lists the threads of ts that are open at now: neither closed
// nor removed, and, when asleep, with a last change less than listAsleep
// ago. Its last line counts the others by state.
func (l lister) openListing(ts []control.ThreadInfo, now time.Time) string {
	if len(ts) == 0 {
		return "No threads in this channel."
	}
	var open []control.ThreadInfo
	others := map[control.State]int{}
	for _, t := range ts {
		switch {
		case t.State == control.Closed, t.State == control.Removed,
			t.State == control.Asleep && !t.Restricted && now.Sub(t.Updated) >= listAsleep:
			others[t.State]++
		default:
			open = append(open, t)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d open threads in this channel:\n", len(open))
	l.listThreads(&b, open)
	var counts []string
	for _, s := range []control.State{control.Asleep, control.Closed, control.Removed} {
		if n := others[s]; n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, s))
		}
	}
	if len(counts) == 0 {
		b.WriteString("No others.\n")
	} else {
		fmt.Fprintf(&b, "Others, not listed: %s; state all lists them.\n", strings.Join(counts, ", "))
	}
	return b.String()
}

// listThreads writes one line for each thread of ts. A thread that text from
// outside marks, in its current conversation, its last turn, the turn that
// wrote its last line or the conversation its title came from, or whose
// provenance is not known, is listed by number, state and kind alone
// (design, section 7.1, "Text by others", rule 4).
func (l lister) listThreads(b *strings.Builder, ts []control.ThreadInfo) {
	for _, t := range ts {
		if t.Restricted {
			fmt.Fprintf(b, "#%d %s %s\n", t.ID, t.Kind, t.State)
			continue
		}
		e := listedEntry(l.ctx, l.scope, l.revision, t)
		m := e.Metadata
		if m == nil {
			fmt.Fprintf(b, "#%d %s, kind %s; %s\n", e.Number, e.State, orNone(string(e.Kind)), listWithheld)
			continue
		}
		fmt.Fprintf(b, "#%d %s %q, started by %s, updated %s; repository %s, agent %s, model %s, effort %s", e.Number, e.State, m.Title, m.StartedBy,
			m.Updated, m.Repo, orNone(m.Agent), orNone(m.Model), orNone(m.Effort))
		if m.Last != "" {
			fmt.Fprintf(b, "; last: %s", m.Last)
		}
		b.WriteByte('\n')
	}
}

// listWithheld ends the line of a thread listed by number, state and kind
// alone.
const listWithheld = "title, output and the rest withheld: text from outside marks it, or where its text came from is not known"

// orNone is s, or "(none)" when it is empty: a thread with no repository,
// or an agent, a model or an effort not known yet.
func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// userinfo is the user and password of a URL, which may be a credential:
// up to the last "@" before the path, since a password may hold one.
var userinfo = regexp.MustCompile(`(://)[^/\s]*@`)

// repository is a thread's repository as the tools show it: its address
// without the user and password of a URL, or "(none)".
func repository(address string) string {
	return orNone(userinfo.ReplaceAllString(address, "${1}***@"))
}

func detail(d control.ThreadDetail, max int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Thread #%d: %s\nState: %s, since %s\nStarted by: %s\nRepository: %s\nAgent: %s, model: %s, effort: %s\n", d.ID, d.Title, d.State,
		d.Updated.UTC().Format("2006-01-02 15:04Z"), d.StartedBy, repository(d.Repo), orNone(d.Agent), orNone(d.Model), orNone(d.Effort))
	for _, r := range d.Requests {
		kind := "Open question"
		if r.Kind == control.Approval {
			kind = "Open approval"
		}
		fmt.Fprintf(&b, "%s: %s\n", kind, r.Text)
		for _, c := range r.Choices {
			fmt.Fprintf(&b, "  choice: %s\n", c.Label)
		}
	}
	out := d.Recent
	if len(out) > max {
		cut := len(out) - max
		for cut < len(out) && !utf8.RuneStart(out[cut]) {
			cut++
		}
		out = out[cut:]
		fmt.Fprintf(&b, "Latest output, cut: only its last %d bytes are shown.\n", max)
	} else {
		b.WriteString("Latest output:\n")
	}
	if out == "" {
		out = "(none)"
	}
	b.WriteString(out)
	return b.String()
}
