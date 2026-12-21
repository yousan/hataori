// Package session holds the session state machine: the one place where a
// session's state changes, and where turns start and end.
//
// Step is a pure function from (state, input) to (state, events). Machine
// applies it to the store, committing the new state, the turn records and
// the events in one transaction.
package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// InputKind is the kind of an Input.
type InputKind int

// The inputs of the state machine.
const (
	Send         InputKind = iota // API: input from a caller
	Answer                        // API: the answer to an open request
	Close                         // command: close an idle, asleep or failed session; its process is stopped after
	Remove                        // command: mark a closed session removed, once its workspace is in trash
	AgentEvent                    // an event the agent reported
	Exit                          // the agent's process ended
	StartTimeout                  // timer: no SessionReady within the start timeout
	IdleTimeout                   // timer: idle for the idle period
	Wake                          // API: input for an asleep session, which is started again
	Reopen                        // command: take a closed or removed session back to asleep
)

var inputNames = [...]string{"send", "answer", "close", "remove", "agent event", "exit", "start timeout", "idle timeout", "wake", "reopen"}

func (k InputKind) String() string {
	if int(k) < len(inputNames) {
		return inputNames[k]
	}
	return fmt.Sprintf("input(%d)", int(k))
}

// Input is one thing that happened to a session.
type Input struct {
	Files     []control.InputFile // Send, Answer: attachment paths and skipped reasons
	Kind      InputKind
	Principal control.Principal // Send, Answer: who, a person
	From      string            // Send, Answer: the "<client>:<id>" it came from, if relayed
	Key       string            // Send, Answer: the call's safe-to-repeat key
	Text      string            // Send, Answer
	Request   string            // Answer: the agent's id of the request answered
	Agent     agent.Event       // AgentEvent
	Reason    string            // Exit: why; empty for "crashed". Close, Remove: what asked for it, such as "command"; Reopen: ReasonReopen
	Detail    string            // StartTimeout, Exit: what a person may want to read, such as the end of the terminal log
	Link      *control.LinkRef  // Send, Answer: the link it came through, if any
	// Before and After, Send: the text the plugins added around Text, which
	// the agent gets with it; the input event keeps them beside it.
	Before, After string
	// Via, Send and Answer: the way of the daemon's own it came through
	// (control.Caller.Via), since protocol 3.23.
	Via string
}

// given is the data of the input or answer event of in: its text, and who
// gave it, since protocol 2.2.
func given(in Input) map[string]any {
	d := map[string]any{"text": in.Text}
	if len(in.Files) > 0 {
		d["files"] = control.EventFiles(in.Files)
	}
	if in.Principal != "" {
		d["principal"] = string(in.Principal)
	}
	if in.From != "" {
		d["from"] = in.From
	}
	if l := in.Link; l != nil {
		d["link"] = map[string]any{"client": l.Client, "channel": l.Channel, "thread": l.Thread}
	}
	if in.Before != "" {
		d["before"] = in.Before // since protocol 3.18
	}
	if in.After != "" {
		d["after"] = in.After
	}
	if in.Via != "" {
		d["via"] = in.Via // since protocol 3.23
	}
	return d
}

// Stopper is who asks for a turn to be stopped, for the runner's
// Interrupt: the person, the "<client>:<id>" it came from if relayed, and
// the way of the daemon's own it came through (control.Caller.Via). The
// zero Stopper is an interrupt nobody asked for as a stop.
type Stopper struct {
	Principal control.Principal
	From, Via string
}

// KindStop is the event of a Stop that interrupted a turn (since protocol
// 3.23).
const KindStop control.EventKind = "stop"

// Turn-end outcomes and reasons that the state machine adds to the agent's.
const (
	Completion = "completion"
	Blocked    = "blocked"
	Failure    = "failure"

	ReasonCrashed     = string(agent.Crashed)
	ReasonInterrupted = "interrupted"
	// ReasonWindowClosed is why a session taken in from a person's window
	// went asleep: its agent in the window ended, or the window went
	// (design, section 4.8).
	ReasonWindowClosed = "window closed"
	// ReasonReopen is the reason of the state change a reopen makes, from
	// closed or removed to asleep.
	ReasonReopen = "reopen"
)

// BackgroundWait is how long background tasks that a turn left running are
// waited for without news of them: before a supervisor is woken for a turn
// that completed, and before a session whose last turn did not complete may
// be put to sleep or closed all the same.
const BackgroundWait = time.Hour

// CompletedBackgroundWait is how long background tasks that a completed
// turn left running are waited for without news of them before the session
// may be put to sleep or closed all the same. A task such as a watch loop
// that never ends would otherwise keep its agent running without a bound
// (#2189). It is longer than BackgroundWait: a completed turn's tasks are
// expected to end, and a long build or test run reports nothing until then.
const CompletedBackgroundWait = 6 * time.Hour

// Who started a turn.
const (
	ByCaller   = "caller"
	ByAgent    = "agent"
	ByTerminal = "terminal"
)

// ViaTerminal is the via of the input event of a prompt typed at the
// agent's terminal.
const ViaTerminal = "terminal"

// Event kinds written by the state machine.
const (
	KindState       control.EventKind = "state"
	KindTurnStarted control.EventKind = "turn_started"
	KindTurnEnded   control.EventKind = "turn_ended"
	KindInput       control.EventKind = "input"
	KindAnswer      control.EventKind = "answer"
	KindUsage       control.EventKind = "usage"
)

// Snapshot is what Step needs to know about a session.
type Snapshot struct {
	State control.State
	Turn  *OpenTurn // the running turn, if any
	// Aside: the session runs one input in a conversation of its own, its
	// own set aside (sessions.set_aside). One that cannot start goes
	// asleep, not failed: its own conversation is there to resume.
	Aside bool
}

// ended is the state of a session whose agent ends before it was ready.
func (s Snapshot) ended() control.State {
	if s.Aside {
		return control.Asleep
	}
	return control.Failed
}

// OpenTurn is a turn that has started and not ended.
type OpenTurn struct {
	ID        int64  // durable machine identity, zero before insertion
	By        string // ByCaller, ByAgent or ByTerminal
	Principal control.Principal
	From      string // the "<client>:<id>" the input that started it came from
}

// Out is one event Step produces, before it has a position.
type Out struct {
	Kind control.EventKind
	Data map[string]any
}

// Result is the outcome of Step.
type Result struct {
	State control.State
	Start *OpenTurn // a turn to start, after End if both are set
	End   *Ended    // the open turn ends
	Key   string    // the key of the call that started Start
	Out   []Out     // in order; turn events are among them
}

// Ended is how the open turn ended.
type Ended struct {
	Outcome    string // Completion, Blocked or Failure
	Reason     string
	Detail     string // provider explanation of a failed turn, when supplied
	Background int
	Subagents  []string // those of the background tasks that are subagents
}

// ErrRefused is returned by Step for an input that is not allowed in a state.
var ErrRefused = errors.New("refused")

// Step returns what input in does to a session in state s. A refused input
// returns an error wrapping ErrRefused, and changes nothing.
func Step(s Snapshot, in Input) (Result, error) {
	r := Result{State: s.State}
	refuse := func() (Result, error) {
		return Result{}, fmt.Errorf("session: %s in state %s: %w", in.Kind, s.State, ErrRefused)
	}
	to := func(st control.State, reason string) {
		d := map[string]any{"from": string(s.State), "to": string(st)}
		if reason != "" {
			d["reason"] = reason
		}
		r.State = st
		r.Out = append(r.Out, Out{Kind: KindState, Data: d})
	}
	end := func(e Ended) {
		r.End = &e
		d := map[string]any{"by": s.Turn.By, "outcome": e.Outcome, "background": e.Background}
		if s.Turn.Principal != "" {
			d["principal"] = string(s.Turn.Principal)
		}
		if s.Turn.From != "" {
			d["from"] = s.Turn.From
		}
		if e.Reason != "" {
			d["reason"] = e.Reason
		}
		if e.Detail != "" {
			d["detail"] = e.Detail
		}
		if len(e.Subagents) > 0 {
			d["subagents"] = slices.Clone(e.Subagents)
		}
		r.Out = append(r.Out, Out{Kind: KindTurnEnded, Data: d})
	}
	start := func(t OpenTurn, key string) {
		r.Start, r.Key = &t, key
		d := map[string]any{"by": t.By}
		if t.Principal != "" {
			d["principal"] = string(t.Principal)
		}
		if t.From != "" {
			d["from"] = t.From
		}
		if key != "" {
			d["key"] = key
		}
		r.Out = append(r.Out, Out{Kind: KindTurnStarted, Data: d})
	}
	inTurn := s.State == control.Running && s.Turn != nil

	switch in.Kind {
	case Send:
		switch {
		case s.State == control.Idle:
			to(control.Running, "")
			start(OpenTurn{By: ByCaller, Principal: in.Principal, From: in.From}, in.Key)
			r.Out = append(r.Out, Out{Kind: KindInput, Data: given(in)})
		case inTurn:
			r.Out = append(r.Out, Out{Kind: KindInput, Data: given(in)})
		default:
			return refuse()
		}
	case Answer:
		if s.State != control.Waiting && !(in.Request != "" && (inTurn || s.State == control.Idle)) {
			return refuse()
		}
		// An asynchronous question can be answered in its original turn,
		// or after that turn completed. Machine verifies the request is open.
		if !inTurn {
			to(control.Running, "")
			start(OpenTurn{By: ByCaller, Principal: in.Principal, From: in.From}, in.Key)
		}
		d := given(in)
		if in.Request != "" {
			d["request"] = in.Request // the machine makes it the handle
		}
		r.Out = append(r.Out, Out{Kind: KindAnswer, Data: d})
	case Close:
		// No turn runs, no question is open and no session is starting:
		// closing loses nothing the agent was doing. Background tasks and
		// input not yet reported by a turn are checked by the runner's
		// Shut, in the same transaction.
		switch s.State {
		case control.Idle, control.Asleep, control.Failed:
		default:
			return refuse()
		}
		to(control.Closed, in.Reason)
	case Remove:
		if s.State != control.Closed {
			return refuse()
		}
		to(control.Removed, in.Reason)
	case Reopen:
		// Nothing runs: the next message wakes it, as any asleep session.
		// Whether its directory is in place is the core's to see to first.
		if s.State != control.Closed && s.State != control.Removed {
			return refuse()
		}
		to(control.Asleep, ReasonReopen)
	case StartTimeout:
		if s.State != control.Creating {
			return refuse()
		}
		to(s.ended(), string(agent.BlockedAtStart))
		if in.Detail != "" {
			r.Out[len(r.Out)-1].Data["detail"] = in.Detail
		}
	case IdleTimeout:
		if s.State != control.Idle {
			return refuse()
		}
		to(control.Asleep, "idle")
	case Wake:
		if s.State != control.Asleep {
			return refuse()
		}
		to(control.Creating, "wake")
	case Exit:
		reason := in.Reason
		if reason == "" {
			reason = ReasonCrashed
		}
		switch s.State {
		case control.Creating:
			to(s.ended(), reason)
		case control.Idle, control.Waiting:
			to(control.Asleep, reason)
		case control.Running:
			if s.Turn != nil {
				end(Ended{Outcome: Failure, Reason: reason})
			}
			to(control.Asleep, reason)
		default:
			return refuse()
		}
	case AgentEvent:
		if !stepAgent(s, in, &r, to, end, start) {
			return refuse()
		}
	default:
		return refuse()
	}
	return r, nil
}

// stepAgent applies an agent event to r, through the helpers of Step. It
// reports false when the event is refused. in carries the caller of a held
// input, or the person at the terminal (Machine.Typist).
func stepAgent(s Snapshot, in Input, r *Result,
	to func(control.State, string), end func(Ended), start func(OpenTurn, string)) bool {
	e := in.Agent
	live := s.State == control.Idle || s.State == control.Running || s.State == control.Waiting
	switch e.Kind {
	case agent.SessionReady:
		if live {
			// The agent goes on under a new session id, as after a person
			// cleared the conversation: the machine stores the id.
			return true
		}
		if s.State != control.Creating && s.State != control.Asleep {
			return false
		}
		to(control.Idle, "")
	case agent.TurnStarted:
		switch s.State {
		case control.Idle:
			t := OpenTurn{By: ByAgent}
			key := ""
			switch e.StartedBy {
			case agent.ByCaller:
				t = OpenTurn{By: ByCaller, Principal: in.Principal, From: in.From}
				key = in.Key
			case agent.ByTerminal:
				t.By = ByTerminal
			}
			to(control.Running, "")
			start(t, key)
		case control.Running:
			// The agent confirms the turn a caller started; or a person's
			// prompt typed at the terminal reached it before the caller's
			// input did, which the turn the caller started then holds.
		default:
			return false
		}
		if e.StartedBy == agent.ByTerminal && strings.TrimSpace(e.Text) != "" {
			// The prompt typed at the terminal, as input of the person at
			// it (Machine.Typist): every chat link shows it (design,
			// section 5.2). Since protocol 3.24.
			d := map[string]any{"text": e.Text, "via": ViaTerminal}
			if in.Principal != "" {
				d["principal"] = string(in.Principal)
			}
			r.Out = append(r.Out, Out{Kind: KindInput, Data: d})
		}
	case agent.TurnEnded:
		if s.State != control.Running || s.Turn == nil {
			return false
		}
		if (e.NativeTurn != "" && e.Turn == 0) || (e.Turn != 0 && e.Turn != s.Turn.ID) {
			return false
		}
		ended := Ended{Outcome: Completion, Background: e.Background, Subagents: e.Subagents}
		switch e.Status {
		case agent.Interrupted:
			ended.Outcome, ended.Reason = Failure, ReasonInterrupted
		case agent.Failed:
			ended.Outcome, ended.Reason = Failure, string(e.Reason)
			if ended.Reason == "" {
				ended.Reason = string(agent.APIError)
			}
			ended.Detail = e.Text
		}
		end(ended)
		to(control.Idle, "")
	case agent.Request:
		if s.State != control.Running || s.Turn == nil || e.Request == nil {
			return false
		}
		r.Out = append(r.Out, agentOut(e))
		if !e.Request.NonBlocking || e.Request.Approval {
			end(Ended{Outcome: Blocked, Background: e.Background, Subagents: e.Subagents})
			to(control.Waiting, "")
		}
	case agent.RequestWithdrawn:
		if s.State != control.Waiting {
			if !live || e.Request == nil || e.Request.ID == "" {
				return false
			}
			r.Out = append(r.Out, agentOut(e))
			return true
		}
		r.Out = append(r.Out, agentOut(e))
		to(control.Running, "")
		start(OpenTurn{By: ByTerminal}, "")
	case agent.SessionEnded:
		if s.State == control.Creating && e.Reason != "" {
			// It ended before it was ready, for a reason it gave, such as
			// a conversation it cannot resume, or a start-up dialog it may
			// not answer; its text, if any, is for a person.
			to(s.ended(), string(e.Reason))
			if e.Text != "" {
				r.Out[len(r.Out)-1].Data["detail"] = e.Text
			}
			if e.Reason == agent.BlockedAtStart && len(e.Trust) > 0 {
				r.Out[len(r.Out)-1].Data["trust"] = slices.Clone(e.Trust)
			}
			return true
		}
		if !live {
			return false
		}
	case agent.InputTaken:
		return live
	case agent.Usage:
		// Late usage is read also after hataori put the session to sleep
		// right at its turn's end, while its agent is still read; by then an
		// input may have woken it, and its next agent waits for that one's
		// end (creating).
		if !live && !(e.Late && (s.State == control.Asleep || s.State == control.Creating)) {
			return false
		}
		r.Out = append(r.Out, agentOut(e))
	case agent.Unknown:
		if !live {
			return false
		}
	default: // output: text, tools, subagents, files, usage
		if !live {
			return false
		}
		r.Out = append(r.Out, agentOut(e))
	}
	return true
}

var agentKinds = map[agent.Kind]control.EventKind{
	agent.InputWaiting:     "input_waiting",
	agent.Text:             "text",
	agent.PlanUpdated:      "plan_updated",
	agent.ToolStarted:      "tool_started",
	agent.ToolEnded:        "tool_ended",
	agent.SubagentStarted:  "subagent_started",
	agent.SubagentEnded:    "subagent_ended",
	agent.Request:          "request",
	agent.RequestWithdrawn: "request_withdrawn",
	agent.FileOut:          "file_out",
	agent.Usage:            "usage",
}

// agentOut is the event that carries an agent's output to clients.
func agentOut(e agent.Event) Out {
	d := map[string]any{}
	switch e.Kind {
	case agent.InputWaiting:
		d["input"], d["reason"] = e.Input, string(e.Reason)
	case agent.Text:
		d["text"], d["final"] = e.Text, e.Final
	case agent.PlanUpdated:
		d["text"] = activity.Text(e.Text)
	case agent.ToolStarted, agent.ToolEnded:
		d["id"], d["tool"] = e.ID, e.Tool
		if e.Kind == agent.ToolStarted && e.Summary != "" {
			d["summary"] = activity.Limit(activity.Text(e.Summary), 180)
		}
		if e.Activity != "" {
			d["activity"] = activity.Text(e.Activity)
		}
		if e.Kind == agent.ToolStarted && e.Parent != "" {
			d["parent"] = e.Parent
		}
	case agent.SubagentStarted, agent.SubagentEnded:
		d["id"] = e.ID
		if e.Kind == agent.SubagentStarted && e.Tool != "" {
			d["name"] = e.Tool
		}
	case agent.Request, agent.RequestWithdrawn:
		if e.Request != nil {
			d["request"] = e.Request.ID
			if e.Kind == agent.Request {
				d["text"], d["approval"], d["choices"] = e.Request.Text, e.Request.Approval, e.Request.Choices
				if e.Request.Multi {
					d["multi"] = true
				}
			}
		}
	case agent.FileOut:
		d["file"] = e.File
		if len(e.More) > 0 {
			d["more"] = e.More
		}
		if e.Caption != "" {
			d["caption"] = e.Caption
		}
	case agent.Usage:
		if u := e.Usage; u != nil {
			d["input"], d["output"], d["cache_read"], d["cache_write"] = u.Input, u.Output, u.CacheRead, u.CacheWrite
			if u.Model != "" {
				d["model"] = u.Model
			}
			if u.ContextSize > 0 {
				d["context_used"], d["context_size"] = u.ContextUsed, u.ContextSize
			}
		}
	}
	return Out{Kind: agentKinds[e.Kind], Data: d}
}
