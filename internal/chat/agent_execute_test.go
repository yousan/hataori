package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The owner's /agent with options in an idle worker thread switches it
// through the core's SwitchAgent (#2401). Only the idle path is here: a busy
// thread is refused, and nothing waits for its turn to end (#2162 keeps
// that).

// switching is a runner that can end a session for a newer one, as the
// daemon's does, so that the core's SwitchAgent runs in full.
type switching struct {
	*starts
	st   *store.Store
	fail error // returned by Start, after it is recorded, when set
}

func (r *switching) Start(ctx context.Context, l core.Launch) error {
	if err := r.starts.Start(ctx, l); err != nil {
		return err
	}
	return r.fail
}

func (r *switching) Supersede(ctx context.Context, _ int64, end func(*store.Tx) error) error {
	return r.st.Update(ctx, end)
}

func (r *switching) Retire(context.Context, int64) error { return nil }

// switchFront is a front end whose core knows the agents "agent" and
// "other", with an idle worker thread on "agent" shown in its chat thread.
// A finishing driver records the command responses dismissed.
func switchFront(t *testing.T, language string) (*front, control.ThreadID, *finishingDriver) {
	t.Helper()
	var d *finishingDriver
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		d = &finishingDriver{Driver: fe.Driver.(*fake.Driver)}
		fe.Driver = d
		sc := fe.Scopes[channel]
		sc.Language = language
		fe.Scopes[channel] = sc
	})
	id, _ := f.started(t)
	f.core.Runner = &switching{starts: f.runner, st: f.fe.Outbox.Store}
	f.core.Agents = map[string]core.AgentDefaults{"agent": {}, "other": {}}
	f.setState(t, control.Idle)
	// The fake runner never reports the first input; the daemon's clears
	// it once the agent did. Until then the core counts the thread busy.
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE sessions SET first_input = ''`); err != nil {
		t.Fatal(err)
	}
	f.showing(t)
	return f, id, d
}

// setState puts the thread and its session in state.
func (f *front) setState(t *testing.T, state control.State) {
	t.Helper()
	for _, q := range []string{`UPDATE sessions SET state = ?`, `UPDATE threads SET state = ?`} {
		if _, err := f.fe.Outbox.Store.DB.Exec(q, string(state)); err != nil {
			t.Fatal(err)
		}
	}
}

// switchArgs are /agent's options.
func switchArgs(agent, model, effort string) []surface.Arg {
	var args []surface.Arg
	for _, a := range []surface.Arg{{Name: "agent", Value: agent}, {Name: "model", Value: model}, {Name: "effort", Value: effort}} {
		if a.Value != "" {
			args = append(args, a)
		}
	}
	return args
}

// sessionsOf returns the thread's sessions as "agent model effort state".
func (f *front) sessionsOf(t *testing.T, id control.ThreadID) []string {
	t.Helper()
	rows, err := f.fe.Outbox.Store.DB.Query(`SELECT agent, model, effort, state FROM sessions WHERE thread_id = ? ORDER BY id`, int64(id))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var agent, model, effort, state string
		if err := rows.Scan(&agent, &model, &effort, &state); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Join([]string{agent, model, effort, state}, " "))
	}
	return out
}

// replacements counts the thread's session_replaced events.
func (f *front) replacements(t *testing.T, id control.ThreadID) int {
	t.Helper()
	var n int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id = ? AND kind = 'session_replaced'`, int64(id)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The owner's /agent with an agent, model and effort in an idle worker
// thread switches it once, with the command's own key, the owner as the
// caller, the values given unchanged, and the thread's handoff as the new
// session's first input. The command gets no answer of its own: its
// response is dismissed and the thread shows the one switched-agent line.
// Delivered again, the same command switches nothing more and shows
// nothing more.
func TestAgentCommandSwitchesAnIdleWorkerThread(t *testing.T) {
	f, id, d := switchFront(t, "")
	conv := f.conv(id)
	launches := len(f.runner.all())
	handoffText, err := handoff.Compose(context.Background(), f.fe.Outbox.Store.DB, id, handoff.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	c := f.command(conv, fake.Person(owner), "sw1", agentCommand, switchArgs("other", "Model-X ", "high")...)
	line := "This thread switched to other."
	f.postedUntil(t, id, line)

	if got := f.sessionsOf(t, id); len(got) != 2 || got[0] != "agent   closed" || got[1] != "other Model-X  high creating" {
		t.Fatalf("sessions %q, want the old one closed and one on other", got)
	}
	ls := f.runner.all()[launches:]
	if len(ls) != 1 {
		t.Fatalf("%d launches, want 1", len(ls))
	}
	l := ls[0]
	if l.Key != "agent:sw1" || l.Agent != "other" || l.Model != "Model-X " || l.Effort != "high" || l.Thread != id {
		t.Errorf("launched %+v, want the command's key and values", l)
	}
	if l.From != f.fe.from(fake.Person(owner)) || l.Principal != control.Principal("owner") {
		t.Errorf("launched as from %q, principal %q; want the owner", l.From, l.Principal)
	}
	if l.Input.Text != handoffText {
		t.Errorf("first input %q, want the thread's handoff %q", l.Input.Text, handoffText)
	}
	var key string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT key FROM inbox WHERE key LIKE 'switch:%'`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if key != "switch:"+channel+"\x00agent:sw1" {
		t.Errorf("switch recorded under %q, want the command's key", key)
	}

	f.command(conv, fake.Person(owner), "sw1", agentCommand, switchArgs("other", "Model-X ", "high")...)
	f.settled(t, conv)
	if n := f.replacements(t, id); n != 1 {
		t.Errorf("%d replacements after the command was delivered again, want 1", n)
	}
	if got := f.sessionsOf(t, id); len(got) != 2 {
		t.Errorf("sessions %q after the command was delivered again", got)
	}
	if n := len(f.runner.all()) - launches; n != 1 {
		t.Errorf("%d launches after the command was delivered again, want 1", n)
	}
	if got := answersTo(f.driver, conv, c); len(got) != 0 {
		t.Errorf("the command was answered %q; the switched line is its only notice", got)
	}
	posts := postsIn(f.driver, conv)
	if n := strings.Count(strings.Join(posts, "|"), line); n != 1 {
		t.Errorf("the thread shows the switched line %d times: %q", n, posts)
	}
	if len(d.finishes) != 2 || d.finishes[0] != *c.Reply || d.finishes[1] != *c.Reply {
		t.Errorf("dismissed %+v, want the command's response each time", d.finishes)
	}
	if h := f.runner.handed(); len(h) != 0 {
		t.Errorf("handed %q to the agent", h)
	}
}

// A switch that is recorded but whose new agent does not start is not
// reported as not made: the thread shows its switched-agent line, and the
// owner is told the new agent did not start.
func TestAgentCommandReportsASwitchWhoseAgentDidNotStart(t *testing.T) {
	f, id, d := switchFront(t, "")
	f.core.Runner.(*switching).fail = errors.New("no agent here")
	conv := f.conv(id)
	c := f.command(conv, fake.Person(owner), "sw1", agentCommand, switchArgs("other", "", "")...)
	// The not-started answer may already follow the switched-agent line.
	waitFor(t, "the switched-agent post", func() bool {
		return slices.Contains(postsIn(f.driver, conv), "This thread switched to other.")
	})
	f.settled(t, conv)
	want := fmt.Sprintf("Thread #%d switched to other, but the new agent did not start. The reason is in the log.", id)
	if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != want {
		t.Errorf("answered %q, want %q", got, want)
	}
	if n := f.replacements(t, id); n != 1 {
		t.Errorf("%d replacements, want 1", n)
	}
	if len(d.finishes) != 0 {
		t.Errorf("dismissed %+v; the failed start is answered", d.finishes)
	}
}

// A command that was answered stays answered: delivered again once the
// thread is idle, it switches nothing, launches nothing and shows nothing
// more. Otherwise the owner, told that nothing was switched or queued, would
// find the thread switched after all.
func TestAgentCommandRefusedStaysRefusedWhenDeliveredAgain(t *testing.T) {
	f, id, d := switchFront(t, "")
	f.setState(t, control.Running)
	conv := f.conv(id)
	launches := len(f.runner.all())
	c := f.command(conv, fake.Person(owner), "b1", agentCommand, switchArgs("other", "", "")...)
	f.settled(t, conv)
	want := fmt.Sprintf("Thread #%d is busy: /agent switches only an idle thread for now and does not wait for the turn to end. "+
		"Nothing was switched or queued, and the turn goes on. Use /agent again when the thread is idle.", id)
	if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != want {
		t.Fatalf("answered %q, want %q", got, want)
	}
	f.setState(t, control.Idle)
	before := f.rowsOf(t)
	f.command(conv, fake.Person(owner), "b1", agentCommand, switchArgs("other", "", "")...)
	f.settled(t, conv)
	if n := f.replacements(t, id); n != 0 {
		t.Errorf("%d replacements after the refused command was delivered again, want 0", n)
	}
	if after := f.rowsOf(t); after != before {
		t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
	}
	if got := f.sessionsOf(t, id); len(got) != 1 {
		t.Errorf("sessions %q after the refused command was delivered again", got)
	}
	if n := len(f.runner.all()) - launches; n != 0 {
		t.Errorf("%d launches after the refused command was delivered again, want 0", n)
	}
	if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != want {
		t.Errorf("answered %q after it was delivered again, want the busy answer only", got)
	}
	if len(d.finishes) != 0 {
		t.Errorf("dismissed %+v; the refusal is the owner's only word on it", d.finishes)
	}
	// Another command is its own request: the idle thread switches.
	f.command(conv, fake.Person(owner), "b2", agentCommand, switchArgs("other", "", "")...)
	f.postedUntil(t, id, "This thread switched to other.")
	if n := f.replacements(t, id); n != 1 {
		t.Errorf("%d replacements after a new command, want 1", n)
	}
}

// The answer that a switch's new agent did not start is the owner's only
// sign of it: the same command delivered again does not dismiss it.
func TestAgentCommandNotStartedAnswerIsNotDismissedWhenDeliveredAgain(t *testing.T) {
	f, id, d := switchFront(t, "")
	f.core.Runner.(*switching).fail = errors.New("no agent here")
	conv := f.conv(id)
	c := f.command(conv, fake.Person(owner), "sw1", agentCommand, switchArgs("other", "", "")...)
	// The not-started answer may already follow the switched-agent line.
	waitFor(t, "the switched-agent post", func() bool {
		return slices.Contains(postsIn(f.driver, conv), "This thread switched to other.")
	})
	f.settled(t, conv)
	f.command(conv, fake.Person(owner), "sw1", agentCommand, switchArgs("other", "", "")...)
	f.settled(t, conv)
	if got := answersTo(f.driver, conv, c); len(got) != 1 {
		t.Errorf("answered %q, want the not-started answer once", got)
	}
	if n := f.replacements(t, id); n != 1 {
		t.Errorf("%d replacements, want 1", n)
	}
	if len(d.finishes) != 0 {
		t.Errorf("dismissed %+v; the not-started answer must stay", d.finishes)
	}
}

// A switch that is not made changes nothing: the sessions, rows and events
// stay as they were, no agent is launched, interrupted or handed input,
// and the owner gets one answer in the channel's language. Anyone else's
// command gets no answer and one log line.
func TestAgentCommandSwitchesNothingWhenRefused(t *testing.T) {
	busy := "Thread #%d is busy: /agent switches only an idle thread for now and does not wait for the turn to end. " +
		"Nothing was switched or queued, and the turn goes on. Use /agent again when the thread is idle."
	invalid := "Not switched: /agent takes agent, then optionally model and effort, each at most once and not blank. Nothing was changed."
	for _, tc := range []struct {
		name     string
		language string
		author   surface.Author
		state    control.State
		args     []surface.Arg
		want     string // %d is the thread; empty for no answer
	}{
		{name: "running turn", author: fake.Person(owner), state: control.Running, args: switchArgs("other", "", ""), want: busy},
		{name: "running turn ja", language: "ja", author: fake.Person(owner), state: control.Running, args: switchArgs("other", "", ""),
			want: "スレッド #%d は作業中です。今の /agent は待機中のスレッドだけを切り替え、ターンの終わりを待ちません。何も切り替えず、予約もしていません。ターンはそのまま続きます。スレッドが待機中になってから、もう一度 /agent を使ってください。"},
		{name: "unknown agent", author: fake.Person(owner), args: switchArgs("nosuch", "", ""),
			want: "Not switched: no agent named nosuch is configured. Thread #%d was not changed."},
		{name: "same agent", author: fake.Person(owner), args: switchArgs("agent", "", ""),
			want: "Not switched: hataori refused to switch thread #%d to agent. The reason is in the log. Nothing was changed."},
		{name: "unknown effort", author: fake.Person(owner), args: switchArgs("other", "", "huge"),
			want: "Not switched: huge is no effort. Use one of " + strings.Join(Efforts, ", ") + "."},
		{name: "model without agent", author: fake.Person(owner), args: switchArgs("", "m", ""), want: invalid},
		{name: "unknown option", author: fake.Person(owner), args: []surface.Arg{{Name: "agent", Value: "other"}, {Name: "machine", Value: "m1"}}, want: invalid},
		{name: "blank agent", author: fake.Person(owner), args: []surface.Arg{{Name: "agent", Value: " "}}, want: invalid},
		{name: "repeated agent", author: fake.Person(owner), args: []surface.Arg{{Name: "agent", Value: "other"}, {Name: "agent", Value: "other"}}, want: invalid},
		{name: "member", author: fake.Person(hook), args: switchArgs("other", "", "")},
		{name: "outsider", author: fake.Person(outsider), args: switchArgs("other", "", "")},
		{name: "webhook", author: fake.Webhook(hook), args: switchArgs("other", "", "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id, d := switchFront(t, tc.language)
			if tc.state != "" {
				f.setState(t, tc.state)
			}
			conv := f.conv(id)
			before := f.rowsOf(t)
			launches := len(f.runner.all())
			n := len(f.log.lines())
			c := f.command(conv, tc.author, "r1", agentCommand, tc.args...)
			f.settled(t, conv)
			got := answersTo(f.driver, conv, c)
			if tc.want == "" {
				if len(got) != 0 {
					t.Errorf("answered %q, want nothing", got)
				}
				if lines := f.log.lines()[n:]; len(lines) != 1 || !strings.Contains(lines[0], "not the owner") {
					t.Errorf("log %q, want one line", lines)
				}
			} else {
				want := tc.want
				if strings.Contains(want, "%d") {
					want = fmt.Sprintf(want, id)
				}
				if len(got) != 1 || got[0] != want {
					t.Errorf("answered %q, want %q", got, want)
				}
			}
			if after := f.rowsOf(t); after != before {
				t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
			}
			if got := strings.Join(postsIn(f.driver, conv), "|"); strings.Contains(got, "switched to") {
				t.Errorf("the thread shows %q after the command", got)
			}
			if n := len(f.runner.all()) - launches; n != 0 {
				t.Errorf("%d launches", n)
			}
			f.runner.mu.Lock()
			stops := f.runner.stops
			f.runner.mu.Unlock()
			if stops != 0 {
				t.Errorf("the turn was interrupted %d times", stops)
			}
			if h := f.runner.handed(); len(h) != 0 {
				t.Errorf("handed %q to the agent", h)
			}
			if len(d.finishes) != 0 {
				t.Errorf("dismissed %+v; a refusal is answered in place", d.finishes)
			}
		})
	}
}

// The owner's /agent with options outside a worker thread, in the channel
// or in a supervisor's or a conversation's thread, switches nothing and is
// answered as /agent without options is there.
func TestAgentCommandSwitchesNoOtherThread(t *testing.T) {
	f, _, _ := switchFront(t, "")
	before := f.rowsOf(t)
	c := f.command(chanConv, fake.Person(owner), "c1", agentCommand, switchArgs("other", "", "")...)
	f.settled(t, chanConv)
	if got := answersTo(f.driver, chanConv, c); len(got) != 1 || got[0] != notWorker {
		t.Errorf("in the channel: answered %q, want %q", got, notWorker)
	}
	if after := f.rowsOf(t); after != before {
		t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
	}
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		t.Run(string(kind), func(t *testing.T) {
			f, id, _ := switchFront(t, "")
			f.setKind(t, id, kind)
			conv := f.conv(id)
			before := f.rowsOf(t)
			c := f.command(conv, fake.Person(owner), "k1", agentCommand, switchArgs("other", "", "")...)
			f.settled(t, conv)
			if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != notWorker {
				t.Errorf("answered %q, want %q", got, notWorker)
			}
			if after := f.rowsOf(t); after != before {
				t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
			}
		})
	}
}
