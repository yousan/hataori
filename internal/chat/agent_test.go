package chat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// rowsOf returns the rows of the core's tables a command could change, to
// compare before and after it.
func (f *front) rowsOf(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, table := range []string{"threads", "sessions", "turns", "events", "inbox", "pending_inputs", "links"} {
		rows, err := f.fe.Outbox.Store.DB.Query(`SELECT * FROM ` + table + ` ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%s %v\n", table, vals)
		}
		rows.Close()
	}
	return b.String()
}

// answersTo returns the texts posted in conv in answer to command c.
func answersTo(d *fake.Driver, conv surface.Conversation, c surface.Command) []string {
	var out []string
	for _, p := range d.Calls(conv) {
		if p.Op == fake.OpPost && p.Message.ReplyTo != nil && *p.Message.ReplyTo == *c.Reply {
			out = append(out, p.Message.Text)
		}
	}
	return out
}

// /agent is registered once, private, with the optional agent, model and
// effort options (#2401).
func TestAgentCommandIsRegisteredWithOptionalOptions(t *testing.T) {
	var found []surface.CommandSpec
	for _, s := range (&FrontEnd{}).Commands() {
		if s.Name == agentCommand {
			found = append(found, s)
		}
	}
	if len(found) != 1 || !found[0].Private {
		t.Fatalf("/agent registered as %+v, want once, private", found)
	}
	var names []string
	for _, a := range found[0].Args {
		if a.Required {
			t.Errorf("option %q is required", a.Name)
		}
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "agent,model,effort" {
		t.Fatalf("/agent options %q, want agent, model, effort", names)
	}
}

// The owner's /agent in a worker thread answers with the thread's agent,
// model and effort; an empty model or effort is the agent's default.
func TestAgentCommandShowsTheWorkerThreadsAgent(t *testing.T) {
	for _, tc := range []struct {
		name, model, effort, want string
	}{
		{"set", "model-x", "high", "Agent: agent\nModel: model-x\nEffort: high"},
		{"defaults", "", "", "Agent: agent\nModel: the agent's default\nEffort: the agent's default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{})
			id, _ := f.started(t)
			if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE sessions SET model = ?, effort = ?`, tc.model, tc.effort); err != nil {
				t.Fatal(err)
			}
			conv := f.conv(id)
			before := f.rowsOf(t)
			c := f.command(conv, fake.Person(owner), "a1", agentCommand)
			f.settled(t, conv)
			want := fmt.Sprintf("Thread #%d\n%s", id, tc.want)
			if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != want {
				t.Fatalf("answered %q, want %q", got, want)
			}
			if after := f.rowsOf(t); after != before {
				t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
			}
		})
	}
}

// Anyone but the owner, a member of the channel or not, gets nothing from
// /agent: no answer, one log line, and the thread's sessions, rows and
// events stay as they were.
func TestAgentCommandOfANonOwnerIsRefused(t *testing.T) {
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	conv := f.conv(id)
	before := f.rowsOf(t)
	posts := len(postsIn(f.driver, conv))
	for i, author := range []surface.Author{fake.Person(hook), fake.Person(outsider), fake.Person("guest-9"), fake.Webhook(hook)} {
		n := len(f.log.lines())
		f.command(conv, author, fmt.Sprintf("n%d", i), agentCommand)
		if lines := f.log.lines()[n:]; len(lines) != 1 || !strings.Contains(lines[0], "not the owner") || !strings.Contains(lines[0], "author="+author.ID) {
			t.Errorf("%+v: log %q, want one line", author, lines)
		}
	}
	f.settled(t, conv)
	if got := postsIn(f.driver, conv)[posts:]; strings.Join(got, "|") != "marker" {
		t.Errorf("the thread shows %q after the commands", got)
	}
	if after := f.rowsOf(t); after != before {
		t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
	}
	if h := f.runner.handed(); len(h) != 0 {
		t.Errorf("handed %q to the agent", h)
	}
}

// The owner's /agent in a channel, or in a thread that is no worker's (a
// supervisor's, a conversation with one), is refused with one line, and
// changes nothing.
func TestAgentCommandOutsideAWorkerThreadIsRefused(t *testing.T) {
	f := newFront(t, workspaces{})
	c := f.command(chanConv, fake.Person(owner), "c1", agentCommand)
	f.settled(t, chanConv)
	if got := answersTo(f.driver, chanConv, c); len(got) != 1 || got[0] != notWorker {
		t.Errorf("in the channel: answered %q, want %q", got, notWorker)
	}
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		t.Run(string(kind), func(t *testing.T) {
			f := newFront(t, workspaces{})
			id, _ := f.started(t)
			f.setKind(t, id, kind)
			conv := f.conv(id)
			before := f.rowsOf(t)
			c := f.command(conv, fake.Person(owner), "k1", agentCommand)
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
