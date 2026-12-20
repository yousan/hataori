package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
)

// lampEvents feeds turn events to the lamps of thread 1 and returns the
// rows they give, in order.
type lampEvents struct {
	t   *testing.T
	f   *front
	r   *reader
	pos uint64
	// The thread's conversations at the next event; lampThread if none.
	convs []surface.Conversation
	// The scope of the next event's control.Event; empty for none.
	scope string
}

func newLampEvents(t *testing.T, opts ...func(*FrontEnd)) *lampEvents {
	f := newFront(t, workspaces{}, opts...)
	return &lampEvents{t: t, f: f, r: &reader{
		api:  f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}),
		lamp: map[control.ThreadID]*lampState{}, lampKnown: map[control.ThreadID]bool{}}}
}

var lampThread = surface.Conversation{Channel: channel, Thread: "t1"}

func (l *lampEvents) send(kind string, data map[string]any) []Row {
	l.t.Helper()
	l.pos++
	data["session"], data["turn"] = 1, int(l.pos)
	b, _ := json.Marshal(data)
	convs := l.convs
	if convs == nil {
		convs = []surface.Conversation{lampThread}
	}
	rows, err := l.f.fe.lamps(context.Background(), l.r, control.Event{Pos: l.pos, Thread: 1, Scope: l.scope, Kind: control.EventKind(kind), Data: b}, convs)
	if err != nil {
		l.t.Fatal(err)
	}
	return rows
}

func (l *lampEvents) sender(key string, s sender) {
	l.t.Helper()
	if err := l.f.fe.rememberSender(context.Background(), key, s); err != nil {
		l.t.Fatal(err)
	}
}

func pinged(rows []Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Message.Notify...)
	}
	return out
}

// A press that the core refused comes first: the turn of the answer it
// accepted pings who gave that answer.
func TestThePingOfAnAnswerGoesToWhoseAnswerWasTaken(t *testing.T) {
	l := newLampEvents(t)
	msg := surface.MessageRef{Conv: lampThread, ID: "m1"}
	l.sender("m1", sender{lamp: "message", msg: msg, ping: "ada"})
	l.send("turn_started", map[string]any{"by": "caller", "key": "m1", "from": "chat:ada"})
	l.send("turn_ended", map[string]any{"by": "caller", "outcome": "blocked", "background": 0})
	l.sender("answer:1:q1", sender{lamp: "answer"}) // recorded by a guest's press, refused
	l.send("turn_started", map[string]any{"by": "caller", "key": "answer:1:q1", "from": "chat:grace"})
	rows := l.send("turn_ended", map[string]any{"by": "caller", "outcome": "completion", "background": 0})
	if p := pinged(rows); len(p) != 1 || p[0] != "grace" {
		t.Fatalf("the answer's turn pinged %v, want the person whose answer was taken", p)
	}
	// A turn the agent then starts by itself, failing, pings that caller.
	l.send("turn_started", map[string]any{"by": "agent"})
	rows = l.send("turn_ended", map[string]any{"by": "agent", "outcome": "failure", "background": 0})
	if p := pinged(rows); len(p) != 1 || p[0] != "grace" {
		t.Fatalf("the agent's turn pinged %v, want the last caller", p)
	}
}

// Input this front end did not give, such as one from the control socket,
// lamps nothing and pings nobody.
func TestATurnOfInputFromElsewhereLeavesTheLampsAlone(t *testing.T) {
	l := newLampEvents(t)
	l.sender("m1", sender{lamp: "message", msg: surface.MessageRef{Conv: lampThread, ID: "m1"}, ping: "ada"})
	l.send("turn_started", map[string]any{"by": "caller", "key": "m1"})
	l.send("turn_ended", map[string]any{"by": "caller", "outcome": "completion", "background": 0})
	rows := append(l.send("turn_started", map[string]any{"by": "caller", "key": "elsewhere-1", "from": "chat:ada"}),
		l.send("turn_ended", map[string]any{"by": "caller", "outcome": "failure", "background": 0})...)
	if len(rows) != 0 {
		t.Fatalf("rows %+v, want none", rows)
	}
}

// The turn of a message in a chat thread whose channel left show_in lamps
// nothing there, and pings in the thread's own conversation (#572).
func TestNoLampOrPingInAChannelNoLongerServed(t *testing.T) {
	gone := surface.Conversation{Channel: "c9", Thread: "t9"}
	start := func(t *testing.T) *lampEvents {
		l := newLampEvents(t)
		l.convs = []surface.Conversation{lampThread, gone}
		l.sender("m9", sender{lamp: "message", msg: surface.MessageRef{Conv: gone, ID: "m9"}, ping: "ada"})
		if rows := l.send("turn_started", map[string]any{"by": "caller", "key": "m9", "from": "chat:ada"}); len(rows) != 1 || rows[0].Conv != gone {
			t.Fatalf("the rows while the channel is listed: %+v", rows)
		}
		return l
	}
	check := func(t *testing.T, rows []Row, ping string) {
		t.Helper()
		for _, r := range rows {
			if r.Conv != lampThread || r.On != nil && r.On.Conv != lampThread || r.Message.ReplyTo != nil {
				t.Errorf("a row in or to the channel that left: %+v", r)
			}
		}
		if p := pinged(rows); len(p) != 1 || p[0] != ping {
			t.Errorf("pinged %v, want %s", p, ping)
		}
	}
	t.Run("the turn ends", func(t *testing.T) {
		l := start(t)
		l.convs = nil
		check(t, l.send("turn_ended", map[string]any{"by": "caller", "outcome": "completion", "background": 0}), "ada")
		// A turn the agent starts by itself later.
		rows := l.send("turn_started", map[string]any{"by": "agent"})
		check(t, append(rows, l.send("turn_ended", map[string]any{"by": "agent", "outcome": "failure", "background": 0})...), "ada")
	})
	t.Run("another message takes over", func(t *testing.T) {
		l := start(t)
		l.send("turn_ended", map[string]any{"by": "caller", "outcome": "blocked", "background": 0})
		l.convs = nil
		l.sender("m1", sender{lamp: "message", msg: surface.MessageRef{Conv: lampThread, ID: "m1"}, ping: "grace"})
		rows := l.send("turn_started", map[string]any{"by": "caller", "key": "m1", "from": "chat:grace"})
		if len(rows) != 1 || rows[0].Conv != lampThread {
			t.Errorf("the rows of the message that took over: %+v", rows)
		}
	})
}

// recorded runs the real session machine of thread id's session 1 and
// feeds the events it records to the lamps, as the show loop would.
type recorded struct {
	t    *testing.T
	f    *front
	r    *reader
	m    *session.Machine
	id   control.ThreadID
	seq  uint64
	seen uint64
}

func (rc *recorded) agent(e agent.Event) []Row {
	rc.t.Helper()
	rc.seq++
	e.Seq = rc.seq
	if err := rc.m.Apply(context.Background(), 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
		rc.t.Fatal(err)
	}
	return rc.rows()
}

// rows are the lamp rows of the events recorded since the last call.
func (rc *recorded) rows() []Row {
	rc.t.Helper()
	ctx := context.Background()
	var evs []control.Event
	if err := rc.r.scan(ctx, rc.id, 1<<62, func(e control.Event) {
		if e.Pos > rc.seen {
			evs = append(evs, e)
		}
	}); err != nil {
		rc.t.Fatal(err)
	}
	var rows []Row
	for _, e := range evs {
		rc.seen = e.Pos
		got, err := rc.f.fe.lampRows(ctx, rc.r, e, []surface.Conversation{rc.f.conv(rc.id)})
		if err != nil {
			rc.t.Fatal(err)
		}
		rows = append(rows, got...)
	}
	return rows
}

func lampOf(t *testing.T, rows []Row) surface.Status {
	t.Helper()
	var s surface.Status
	n := 0
	for _, r := range rows {
		if r.Op == Lamp {
			s, n = r.Status, n+1
		}
	}
	if n == 0 {
		t.Fatalf("no lamp in %+v", rows)
	}
	return s
}

func pingText(rows []Row) string {
	for _, r := range rows {
		if len(r.Message.Notify) > 0 {
			return r.Message.Text
		}
	}
	return ""
}

// A turn that completes while an asynchronous question of the agent is
// still open waits for its answer, as one that ended blocked: the lamp
// waits and the caller is pinged, for a turn the agent started by itself
// too; once the question is withdrawn and the session is idle, the lamp is
// done (#1986). The events are the session machine's own.
// questionTurn starts thread id's session and a turn of a message of ada's,
// in which the agent asks an asynchronous question.
func questionTurn(t *testing.T) (*front, *recorded) {
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	rc := &recorded{t: t, f: f, id: id, m: &session.Machine{Store: f.fe.Outbox.Store}, r: &reader{
		api:  f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}),
		lamp: map[control.ThreadID]*lampState{}, lampKnown: map[control.ThreadID]bool{}}}
	rc.agent(agent.Event{Kind: agent.SessionReady})
	msg := surface.MessageRef{Conv: f.conv(id), ID: "m1"}
	if err := f.fe.rememberSender(context.Background(), "m1", sender{lamp: "message", msg: msg, ping: "ada"}); err != nil {
		t.Fatal(err)
	}
	owner := f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend})
	if err := owner.Send(context.Background(), id, "m1", control.Input{Text: "pick a colour"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if s := lampOf(t, rc.rows()); s != surface.Working {
		t.Fatalf("the caller's turn started with the lamp %v", s)
	}
	question := &agent.RequestInfo{ID: "colour", Text: "Which colour?", Choices: []string{"blue", "green"}, NonBlocking: true}
	rc.agent(agent.Event{Kind: agent.Request, Request: question})
	return f, rc
}

// A turn that completes while an asynchronous question of the agent is
// still open waits for its answer, as one that ended blocked: the lamp
// waits and the caller is pinged, for a turn the agent started by itself
// too; once the question is withdrawn and the session is idle, the lamp is
// done (#1986). The events are the session machine's own.
func TestACompletedTurnWithAnOpenQuestionWaits(t *testing.T) {
	_, rc := questionTurn(t)
	rows := rc.agent(agent.Event{Kind: agent.TurnEnded})
	if s := lampOf(t, rows); s != surface.Waiting {
		t.Errorf("the caller's turn completed with the question open: lamp %v, want waiting", s)
	}
	if p, text := pinged(rows), pingText(rows); len(p) != 1 || p[0] != "ada" || text != "Waiting for your answer." {
		t.Errorf("the caller's turn pinged %v with %q, want ada waiting", p, text)
	}

	rc.agent(agent.Event{Kind: agent.TurnStarted, StartedBy: agent.ByAgent})
	rows = rc.agent(agent.Event{Kind: agent.TurnEnded})
	if s := lampOf(t, rows); s != surface.Waiting {
		t.Errorf("the agent's turn completed with the question open: lamp %v, want waiting", s)
	}
	if p, text := pinged(rows), pingText(rows); len(p) != 1 || p[0] != "ada" || text != "Waiting for your answer." {
		t.Errorf("the agent's turn pinged %v with %q, want ada waiting", p, text)
	}

	rows = rc.agent(agent.Event{Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "colour"}})
	if s := lampOf(t, rows); s != surface.Done {
		t.Errorf("the question was withdrawn while idle: lamp %v, want done", s)
	}
}

// A question answered within its turn leaves nothing open: the turn
// completes done, as any other.
func TestATurnWhoseQuestionWasAnsweredIsDone(t *testing.T) {
	f, rc := questionTurn(t)
	api := f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpAnswer})
	if err := api.Answer(context.Background(), session.RequestHandle(1, "colour"), control.Answer{Choices: []string{"green"}}); err != nil {
		t.Fatal(err)
	}
	rc.rows()
	rows := rc.agent(agent.Event{Kind: agent.TurnEnded})
	if s := lampOf(t, rows); s != surface.Done {
		t.Errorf("lamp %v, want done", s)
	}
	if text := pingText(rows); text != "Done." {
		t.Errorf("pinged with %q, want done", text)
	}
}
