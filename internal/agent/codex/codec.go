package codex

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// skippedMethods lists notifications the codec reads without acting on them.
var skippedMethods = map[string]bool{
	"item/agentMessage/delta":           true,
	"item/reasoning/summaryTextDelta":   true,
	"item/reasoning/textDelta":          true,
	"item/commandExecution/outputDelta": true,
	"item/fileChange/outputDelta":       true,
	"thread/status/changed":             true,
	"thread/readState/changed":          true,
	"account/updated":                   true,
	"mcpServer/startupStatus/updated":   true,
	"remoteControl/status/changed":      true,
	"turn/moderationMetadata":           true,
	"turn/diff/updated":                 true,
	"deprecationNotice":                 true,
	"thread/goal/cleared":               true,
	"thread/settings/updated":           true,
}

// skippedItems lists items the codec reads without acting on them.
var skippedItems = map[string]bool{"reasoning": true}

// DefaultInputTimeout is the time allowed for an input to be reported.
const DefaultInputTimeout = 30 * time.Second

// Options configures a Codex codec.
type Options struct {
	// Loaded by Adapter.NewCodec; the codec itself performs no I/O.
	confinedInstructions string
	// Sandbox is the app-server sandbox policy; empty leaves its default.
	Sandbox string
	// ApprovalPolicy is the app-server approval policy; empty leaves its default.
	ApprovalPolicy string
	// InputTimeout is the delivery deadline; zero uses DefaultInputTimeout.
	InputTimeout time.Duration
}

type pendingInput struct {
	input   agent.Input
	at      time.Time
	request int
	turn    string
	steer   bool
	refused bool   // rejected steer retained in arrival order until all replies arrive
	thread  string // frozen native thread for IdleOnly acknowledgement
}

type codec struct {
	mu                sync.Mutex            // protects all codec state
	spec              agent.Spec            // session configuration
	opts              Options               // app-server policies and input timeout
	seq               uint64                // last event sequence number
	next              int                   // next request id
	requests          map[int]string        // outstanding request methods by id
	deferredCompleted map[string]bool       // bounded native completion evidence across warmIO
	deferredReplies   map[int]deferredReply // bounded retained request evidence for Written reconstruction
	session           string                // current thread id
	pendingReady      *agent.Event          // waits for current confined instructions to be injected
	injection         []byte                // exact trusted request reconstructed from retained output
	recoverGate       bool                  // first live tick reconciles an unopened codec's injection
	initialized       bool                  // the app-server answered initialize
	ready             bool                  // the thread has been reported
	closed            bool                  // the session has ended
	running           bool                  // a turn is running or requested
	started           bool                  // the current turn's start has been reported
	steerBlocked      bool                  // a refused input waits for the next turn
	turnID            string                // current turn id
	sent              []*pendingInput       // written inputs awaiting their report
	queue             []agent.Input         // inputs waiting to be written
	nativeTurn        string                // actual provider turn; distinct from an unsent requested turn
	requestState
	toolState
	usageState
	writtenRecovery map[int]*writtenSteer // pending identities only; never evicted during replay
	held            *string               // latest agent text that may be final
	turnError       *wireTurnError        // latest error notification of the current turn
}

// NewCodec returns a translator for one app-server process.
func NewCodec(spec agent.Spec, opts Options) agent.Codec {
	if opts.InputTimeout == 0 {
		opts.InputTimeout = DefaultInputTimeout
	}
	c := &codec{spec: spec, opts: opts, next: 1, requests: make(map[int]string)}
	if spec.Confine != nil {
		// A daemon reconnect replays stdout without calling Open. Reserve the
		// same handshake ids so rate-limit response ordering cannot satisfy
		// the current-instructions gate by accident.
		c.next = 4
		c.recoverGate = true
		c.requests[1], c.requests[2], c.requests[3] = "initialize", "thread/start", RateLimitsRead
		if spec.ResumeID != "" {
			c.requests[2] = "thread/resume"
		}
	}
	return c
}

// emit numbers and appends an event.
func (c *codec) emit(a *agent.Actions, e agent.Event) {
	c.seq++
	e.Seq = c.seq
	a.Events = append(a.Events, e)
}

// write appends a JSON-RPC message and records its request id.
func (c *codec) write(a *agent.Actions, method string, p any, request bool) int {
	m := map[string]any{"method": method, "params": p}
	id := 0
	if request {
		// Pending steers are absent from replayed output. Reserve their IDs
		// without renumbering earlier handshake or instruction requests.
		for c.writtenRecovery[c.next] != nil {
			c.next++
		}
		id = c.next
		c.next++
		m["id"] = id
		c.requests[id] = method
	}
	b, _ := json.Marshal(m)
	a.Write = append(a.Write, append(b, '\n'))
	return id
}

// Open starts the app-server session.
func (c *codec) Open() agent.Actions {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	c.recoverGate = false // this process receives its original handshake actions
	if c.spec.Confine != nil && c.opts.confinedInstructions == "" {
		c.closed = true
		c.emit(&a, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart})
		return a
	}
	if c.spec.Confine != nil {
		c.next = 1 // Open emits the handshake reserved by NewCodec for replay.
	}
	c.write(&a, "initialize", map[string]any{"clientInfo": map[string]any{"name": "hataori", "version": "0"}, "capabilities": map[string]any{"experimentalApi": true}}, true)
	c.write(&a, "initialized", map[string]any{}, false)
	p := map[string]any{}
	if c.spec.Dir != "" {
		p["cwd"] = c.spec.Dir
	}
	if c.spec.Model != "" {
		p["model"] = c.spec.Model
	}
	if c.spec.Instructions != "" {
		p["developerInstructions"] = c.spec.Instructions
	}
	if c.opts.Sandbox != "" {
		p["sandbox"] = c.opts.Sandbox
	}
	if c.opts.ApprovalPolicy != "" {
		p["approvalPolicy"] = c.opts.ApprovalPolicy
	}
	if c.spec.Confine != nil {
		// Keep the complete launch composition for initial context and rebuilds.
		// Resume also needs the acknowledged injection below to refresh history.
		p["developerInstructions"] = c.opts.confinedInstructions
		p["sandbox"] = "read-only"
		p["approvalPolicy"] = "never"
		p["config"] = map[string]any{"features.stable_environment_tools": false}
	}
	method := "thread/start"
	if c.spec.ResumeID != "" {
		method = "thread/resume"
		p["threadId"] = c.spec.ResumeID
		// The reply then holds the thread without its turns, which the
		// codec does not read: a long conversation's would make the reply
		// one line too long to read (#2137).
		p["excludeTurns"] = true
	}
	if c.spec.Effort != "" && (c.spec.ResumeID == "" || c.spec.Confine != nil) {
		if config, ok := p["config"].(map[string]any); ok {
			config["model_reasoning_effort"] = c.spec.Effort
		} else {
			p["config"] = map[string]any{"model_reasoning_effort": c.spec.Effort}
		}
	}
	if c.spec.Confine != nil && method == "thread/start" {
		p["environments"] = []any{}
	}
	c.write(&a, method, p, true)
	c.readLimits(&a)
	return a
}

// flush writes the next queued input when the session can accept it.
func (c *codec) flush(a *agent.Actions) {
	if c.flushSteers(a) {
		return
	}
	if !c.ready || c.closed || c.running || len(c.sent) > 0 || len(c.queue) == 0 {
		return
	}
	if c.queue[0].IdleOnly && (len(a.Write) != 0 || len(a.Reply) != 0) {
		return // finish ordinary cleanup/replies before emitting a deferred submission
	}
	in := c.queue[0]
	c.queue = c.queue[1:]
	p := map[string]any{"threadId": c.session, "input": []any{c.textInput(in.Text)}}
	if c.spec.Effort != "" {
		p["effort"] = c.spec.Effort
	}
	if c.spec.Confine != nil {
		p["environments"] = []any{}
	}
	id := c.write(a, "turn/start", p, true)
	a.Inputs = append(a.Inputs, in.ID)
	c.sent = append(c.sent, &pendingInput{input: in, request: id, thread: c.session})
	c.running = true
}

// Input records or queues an input.
func (c *codec) Input(in agent.Input) (agent.Actions, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	if in.Written {
		if in.IdleOnly {
			return c.restoreDeferred(in)
		}
		c.sent = append(c.sent, &pendingInput{input: in, at: in.WrittenAt})
		return a, nil
	}
	c.queue = append(c.queue, in)
	c.flush(&a)
	return a, nil
}

// Answer answers an open request.
func (c *codec) Answer(answer agent.Answer) (agent.Actions, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answer(answer)
}

// Interrupt requests an end to the current turn when its ID is known.
func (c *codec) Interrupt() agent.Actions {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	if c.running && c.turnID != "" {
		c.write(&a, "turn/interrupt", map[string]any{"threadId": c.session, "turnId": c.turnID}, true)
	}
	return a
}

// Tick reconciles an unopened codec's instruction gate, expires unreported
// inputs and writes the next queued input.
func (c *codec) Tick(now time.Time) agent.Actions {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	if c.recoverGate {
		c.recoverGate = false
		// warmIO reconstructs the pending request but discards its Write.
		// The runner reads/commits available output before Tick, so an ack
		// already waiting at the host clears this gate without a retry.
		// Only this trusted, turn-free snapshot is safe to repeat. Keep its
		// original id/bytes: either successful ack releases the same gate.
		if !c.closed && c.pendingReady != nil && len(c.injection) != 0 {
			a.Write = append(a.Write, append([]byte(nil), c.injection...))
		}
	}
	remaining := c.sent[:0]
	for _, s := range c.sent {
		if s.input.IdleOnly && s.input.Written && s.input.WrittenAt.IsZero() {
			remaining = append(remaining, s) // receiver has not proved a completed write
			continue
		}
		// The app-server answers steer requests; if it exits, the session ends.
		// Expiring one would incorrectly end the still-running turn.
		if s.steer {
			remaining = append(remaining, s)
			continue
		}
		if s.at.IsZero() {
			s.at = now
		}
		if !now.Before(s.at.Add(c.opts.InputTimeout)) {
			c.emit(&a, c.failedTurn(s.input.ID, agent.NotDelivered))
			if s.request != 0 {
				delete(c.requests, s.request)
				if !s.steer {
					c.running = s.input.IdleOnly && c.nativeTurn != ""
				}
			}
		} else {
			remaining = append(remaining, s)
		}
	}
	c.sent = remaining
	c.flush(&a)
	return a
}

// Decode translates one app-server line into actions.
func (c *codec) Decode(src agent.Source, line []byte) agent.Actions {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	if src != agent.Output {
		return a
	}
	if c.spec.Confine != nil && c.opts.confinedInstructions == "" && !c.closed {
		c.closed = true
		c.emit(&a, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart})
		return a
	}
	var m message
	if json.Unmarshal(line, &m) != nil {
		c.unknown(&a, line)
		return a
	}
	if c.closed {
		return a
	}
	c.timestamp(&a, m.EmittedAtMS)
	if m.Method == "" {
		c.response(&a, m, line)
		return a
	}
	if len(m.ID) != 0 {
		c.serverRequest(&a, m, line)
		return a
	}
	var p params
	if json.Unmarshal(m.Params, &p) != nil {
		c.unknown(&a, line)
		return a
	}
	if m.Method == "serverRequest/resolved" {
		c.resolved(&a, m.Params)
		return a
	}
	if m.Method == "item/started" {
		c.rememberItem(p)
	}
	if m.Method == "item/completed" {
		c.forgetItem(p.Item.ID)
	}
	if m.Method == "turn/completed" {
		c.forgetThread(p.ThreadID)
		c.withdrawThread(&a, p.ThreadID)
	}
	if m.Method == "turn/started" && (p.ThreadID == "" || c.session == "" || p.ThreadID == c.session) {
		c.withdrawAsync(&a)
	}
	if p.ThreadID != "" && c.session != "" && p.ThreadID != c.session {
		if _, ok := c.subagents[p.ThreadID]; ok {
			switch m.Method {
			case "turn/started":
				c.startChildTurn(&a, p.ThreadID, p.Turn.ID)
			case "item/started", "item/completed":
				c.toolItem(&a, p, m.Method, line)
			case "turn/completed":
				c.completeChildTurn(&a, p.ThreadID, p.Turn.ID)
			}
		}
		return a
	}
	switch m.Method {
	case RateLimitsUpdated:
		c.readLimits(&a)
	case "thread/tokenUsage/updated":
		c.usage(&a, m.Params)
	case "thread/started":
	case "turn/started":
		c.turnStarted(&a, p)
	case "turn/completed":
		c.turnCompleted(&a, p)
	case "turn/plan/updated":
		c.planUpdated(&a, m.Params)
	case "item/started", "item/completed":
		c.item(&a, p, m.Method, line)
	case "error":
		// Kept for the failed turn that follows; a turn that recovers
		// (willRetry) and completes drops it.
		e := p.Error
		c.turnError = &e
	default:
		if !skippedMethods[m.Method] {
			c.unknown(&a, line)
		}
	}
	return a
}

// unknown reports a line the codec does not recognize.
func (c *codec) unknown(a *agent.Actions, line []byte) {
	c.emit(a, agent.Event{Kind: agent.Unknown, Text: string(line)})
}

// response matches a response and updates session or turn state.
func (c *codec) response(a *agent.Actions, m message, line []byte) {
	if len(m.ID) == 0 {
		c.unknown(a, line)
		return
	}
	var id int
	if json.Unmarshal(m.ID, &id) != nil {
		c.unknown(a, line)
		return
	}
	if id >= c.next {
		c.next = id + 1
	}
	if c.rememberWrittenResponse(id, m) {
		return
	}
	method := c.requests[id]
	delete(c.requests, id)
	if m.Error != nil {
		deferredFailure := false
		for _, s := range c.sent {
			if s.request == id && s.input.IdleOnly {
				deferredFailure = true
			}
		}
		c.rememberDeferred(id, deferredReply{err: true})
		c.confirmDeferred(a, id)
		msg := m.Error.Message
		switch {
		case method == "thread/resume" || (method == "" && strings.HasPrefix(msg, "no rollout found for thread id")):
			reason := agent.Reason(msg)
			lower := strings.ToLower(msg)
			if strings.Contains(lower, "not found") || strings.Contains(lower, "no rollout found") {
				reason = agent.CannotResume
			}
			c.closed = true
			c.emit(a, agent.Event{Kind: agent.SessionEnded, Reason: reason})
		case method == "thread/inject_items":
			c.closed = true
			c.injection = nil
			c.emit(a, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart})
		case method == "initialize" || method == "thread/start":
			c.closed = true
			c.emit(a, agent.Event{Kind: agent.SessionEnded, Reason: agent.Reason(msg)})
		case method == "turn/steer":
			c.inputSteerFailed(a, id)
			c.steerFailed(a, id)
			c.flush(a)
		case method == "turn/start":
			for i, s := range c.sent {
				if s.request == id {
					c.emit(a, c.failedTurn(s.input.ID, agent.APIError))
					c.sent = append(c.sent[:i], c.sent[i+1:]...)
					break
				}
			}
			c.running = deferredFailure && c.nativeTurn != ""
			c.flush(a)
		default:
			c.unknown(a, line)
		}
		return
	}
	if method == "thread/inject_items" && c.pendingReady != nil && !c.closed {
		c.injection = nil
		var ack map[string]json.RawMessage
		if json.Unmarshal(m.Result, &ack) != nil || ack == nil || len(ack) != 0 {
			c.closed = true
			c.emit(a, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart})
			return
		}
		c.ready = true
		c.emit(a, *c.pendingReady)
		c.pendingReady = nil
		c.flush(a)
		return
	}
	if id == 1 {
		// Open writes initialize first, so a codec rebuilt without Open
		// knows its answer too.
		c.initialized = true
	}
	delete(c.steers, id)
	if method == "turn/steer" {
		c.inputSteerAccepted(a, id)
	}
	if c.limitResponse(a, method, m.Result, line) {
		return
	}
	var r result
	if json.Unmarshal(m.Result, &r) != nil {
		c.unknown(a, line)
		return
	}
	if r.Thread != nil && !c.ready && !c.closed {
		if c.spec.ResumeID != "" && r.Thread.ID != c.spec.ResumeID {
			c.closed = true
			c.emit(a, agent.Event{Kind: agent.SessionEnded, Reason: agent.WrongSession})
			return
		}
		c.model = r.Model
		c.session = r.Thread.ID
		ready := agent.Event{Kind: agent.SessionReady, SessionID: c.session, Model: r.Model, Effort: r.Effort}
		if c.spec.Confine != nil {
			_, selectionErr := confinedModelCatalog(r.Model, r.Effort)
			// Retained pre-upgrade resume handshakes can report no effort.
			// Only recovery admits that absence; every following turn still
			// sends the validated configured effort explicitly.
			effortMatches := c.spec.Effort == "" || r.Effort == c.spec.Effort || c.recoverGate && c.spec.ResumeID != "" && r.Effort == ""
			if c.opts.confinedInstructions == "" || selectionErr != nil || r.Model != c.spec.Model || !effortMatches {
				c.closed = true
				c.emit(a, agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart})
				return
			}
			c.pendingReady = &ready
			// Resume restores static instructions from history. Inject the current
			// trusted composition into model-visible history before any turn.
			text := "Current supervisor launch instructions replace earlier supervisor instruction snapshots. Preserve the layer precedence within this snapshot.\n\n" + c.opts.confinedInstructions
			c.write(a, "thread/inject_items", map[string]any{"threadId": c.session, "items": []any{map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": text}}}}}, true)
			c.injection = append([]byte(nil), a.Write[len(a.Write)-1]...)
		} else {
			c.ready = true
			c.emit(a, ready)
			c.flush(a)
		}
	}
	if r.Turn != nil {
		if r.Turn.Status == "inProgress" && c.nativeTurn == "" && !c.deferredCompleted[r.Turn.ID] {
			c.nativeTurn = r.Turn.ID
		}
		c.rememberDeferred(id, deferredReply{turn: r.Turn.ID})
		for _, s := range c.sent {
			if s.request == id {
				s.turn = r.Turn.ID
				break
			}
		}
		c.confirmDeferred(a, id)
	}
}

// reportStart emits the current turn start and associates its input.
func (c *codec) reportStart(a *agent.Actions, starter agent.Starter, index int) {
	if c.started {
		return
	}
	e := agent.Event{Kind: agent.TurnStarted, StartedBy: starter}
	if index >= 0 {
		e.Input = c.sent[index].input.ID
		c.sent = append(c.sent[:index], c.sent[index+1:]...)
	}
	c.emit(a, e)
	c.started = true
}

// turnStarted records a turn start and reports it when its input is known.
func (c *codec) turnStarted(a *agent.Actions, p params) {
	c.nativeTurn = p.Turn.ID
	c.steerBlocked = false
	c.running = true
	c.started = false
	c.beginUsage()
	c.turnID = p.Turn.ID
	c.held = nil
	for i, s := range c.sent {
		if !s.input.IdleOnly && !s.steer && s.request != 0 && (s.turn == "" || s.turn == p.Turn.ID) {
			c.reportStart(a, agent.ByCaller, i)
			break
		}
	}
	c.flush(a)
}

// normalize normalizes input text for matching.
func normalize(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

// item handles a started or completed item.
func (c *codec) item(a *agent.Actions, p params, method string, line []byte) {
	if c.toolItem(a, p, method, line) {
		return
	}
	switch p.Item.Type {
	case "userMessage":
		if method == "item/started" && c.started {
			c.matchWrittenSteer(a, p)
		}
		if method == "item/started" && p.ThreadID == c.session {
			c.withdrawAsync(a)
		}
		if !c.started && method == "item/started" {
			var parts []string
			for _, v := range p.Item.Content {
				parts = append(parts, v.Text)
			}
			text := normalize(strings.Join(parts, ""))
			for i, s := range c.sent {
				if s.input.IdleOnly || len(s.input.Command) > 0 {
					continue // only its exact recorded request response confirms this input
				}
				if normalize(c.inputText(s.input.Text)) == text {
					c.reportStart(a, agent.ByCaller, i)
					return
				}
			}
			c.reportStart(a, agent.ByTerminal, -1)
		}
	case "agentMessage":
		if !c.started {
			c.reportStart(a, agent.ByAgent, -1)
		}
		if method != "item/completed" {
			return
		}
		if c.held != nil {
			c.emit(a, agent.Event{Kind: agent.Text, Text: *c.held})
			c.held = nil
		}
		if p.Item.Delivery == "async" && len(p.Item.Questions) > 0 {
			c.asyncQuestion(a, p)
			return
		}
		if p.Item.Phase == "commentary" {
			c.emit(a, agent.Event{Kind: agent.Text, Text: p.Item.Text})
		} else {
			text := p.Item.Text
			c.held = &text
		}
	default:
		if !c.started {
			c.reportStart(a, agent.ByAgent, -1)
		}
		if !skippedItems[p.Item.Type] {
			c.unknown(a, line)
		}
	}
}

// turnCompleted reports the final text and end of a turn.
func (c *codec) turnCompleted(a *agent.Actions, p params) {
	c.completeDeferredTurn(p.Turn.ID)
	if c.nativeTurn == p.Turn.ID {
		c.nativeTurn = ""
	}
	if !c.started {
		c.reportStart(a, agent.ByAgent, -1)
	}
	c.endTools(a)
	if c.held != nil {
		c.emit(a, agent.Event{Kind: agent.Text, Text: *c.held, Final: true})
		c.held = nil
	}
	children := c.backgroundSubagents()
	e := agent.Event{Kind: agent.TurnEnded, Background: len(children), Subagents: children}
	switch p.Turn.Status {
	case "interrupted":
		e.Status = agent.Interrupted
	case "failed":
		e.Status = agent.Failed
		e.Reason = agent.APIError
		// No failed turn has been captured; these names come from the 0.163.0 schema.
		var kind string
		_ = json.Unmarshal(p.Turn.Error.CodexErrorInfo, &kind)
		if c.turnError != nil {
			e.Text = c.turnError.text()
			if kind == "" {
				kind = c.turnError.kind()
			}
		}
		switch kind {
		case "usageLimitExceeded":
			e.Reason = agent.Limit
		case "unauthorized":
			e.Reason = agent.Login
		}
	}
	c.turnError = nil
	c.emit(a, e)
	if e.Status == agent.Interrupted {
		c.write(a, "thread/backgroundTerminals/clean", map[string]any{"threadId": c.session}, true)
	}
	c.running = false
	c.started = false
	c.turnID = ""
	c.steerBlocked = false
	c.flush(a)
}
