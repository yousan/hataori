package chat

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// baseline is what a refused command must leave as it is: the core's rows
// and the number of posts in the conversation.
type baseline struct {
	rows  string
	posts int
}

// settledBaseline takes the baseline once everything written to conv so
// far is posted: the start prompt is written when the thread starts but
// posted whenever the outbox gets to it, so it belongs to the baseline and
// not to what follows (#2413). Its marker has an event of its own, so the
// marker of a later settled is still posted.
func (f *front) settledBaseline(t *testing.T, conv surface.Conversation) baseline {
	t.Helper()
	const ev = 1<<40 + 1<<20
	if err := f.fe.Outbox.Write(context.Background(), row(ev, 0, conv, "baseline")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the baseline marker", func() bool { _, ok, _ := f.fe.Outbox.Sent(context.Background(), ev, 0); return ok })
	return baseline{rows: f.rowsOf(t), posts: len(postsIn(f.driver, conv))}
}

// unsettledBaseline takes the baseline at once, without waiting for what
// is written but not yet posted: the baseline before #2424, kept to show
// that the regression test fails without the settling.
func (f *front) unsettledBaseline(t *testing.T, conv surface.Conversation) baseline {
	t.Helper()
	return baseline{rows: f.rowsOf(t), posts: len(postsIn(f.driver, conv))}
}

// refuseAgentCommands takes a baseline of conv with take, has a member, an
// outsider, a guest and a webhook use /agent there, and returns what went
// wrong: each must log one refusal line, and none may post, change a row or
// hand input to the agent.
func (f *front) refuseAgentCommands(t *testing.T, conv surface.Conversation, take func(*testing.T, surface.Conversation) baseline) []string {
	t.Helper()
	var problems []string
	b := take(t, conv)
	for i, author := range []surface.Author{fake.Person(hook), fake.Person(outsider), fake.Person("guest-9"), fake.Webhook(hook)} {
		n := len(f.log.lines())
		f.command(conv, author, fmt.Sprintf("n%d", i), agentCommand)
		if lines := f.log.lines()[n:]; len(lines) != 1 || !strings.Contains(lines[0], "not the owner") || !strings.Contains(lines[0], "author="+author.ID) {
			problems = append(problems, fmt.Sprintf("%+v: log %q, want one line", author, lines))
		}
	}
	f.settled(t, conv)
	if got := postsIn(f.driver, conv)[b.posts:]; strings.Join(got, "|") != "marker" {
		problems = append(problems, fmt.Sprintf("the thread shows %q after the commands", got))
	}
	if after := f.rowsOf(t); after != b.rows {
		problems = append(problems, fmt.Sprintf("rows changed:\n%s\nwant\n%s", after, b.rows))
	}
	if h := f.runner.handed(); len(h) != 0 {
		problems = append(problems, fmt.Sprintf("handed %q to the agent", h))
	}
	return problems
}

// latePost is a driver that holds the post of one text until a later row
// of the same conversation is in the outbox: the latest the outbox may post
// it, which is what a slow runner showed in #2413.
type latePost struct {
	surface.Driver
	db   *sql.DB
	text string

	mu      sync.Mutex
	held    bool // the post was held
	expired bool // it was let go without a later row
}

func (d *latePost) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	d.mu.Lock()
	hold := m.Text == d.text && !d.held
	d.held = d.held || hold
	d.mu.Unlock()
	if hold {
		for deadline := time.Now().Add(5 * time.Second); ; {
			var n int
			err := d.db.QueryRowContext(ctx, `SELECT count(*) FROM chat_outbox WHERE channel = ? AND thread = ?`,
				conv.Channel, conv.Thread).Scan(&n)
			if err != nil {
				return surface.MessageRef{}, err
			}
			if n > 1 {
				break
			}
			if time.Now().After(deadline) {
				d.mu.Lock()
				d.expired = true
				d.mu.Unlock()
				break
			}
			select {
			case <-ctx.Done():
				return surface.MessageRef{}, ctx.Err()
			case <-time.After(time.Millisecond):
			}
		}
	}
	return d.Driver.Post(ctx, conv, key, m)
}

// The start prompt posted as late as the outbox may post it, after the
// first row written behind it, is in a settled baseline; in one taken at
// once it shows as output of the refused commands (#2413).
func TestAgentRefusalBaselineHoldsALatePrompt(t *testing.T) {
	for _, tc := range []struct {
		name string
		take func(*front) func(*testing.T, surface.Conversation) baseline
		want []string
	}{
		{"settled", func(f *front) func(*testing.T, surface.Conversation) baseline { return f.settledBaseline }, nil},
		{"unsettled", func(f *front) func(*testing.T, surface.Conversation) baseline { return f.unsettledBaseline },
			[]string{`the thread shows ["the prompt" "marker"] after the commands`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var late *latePost
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				late = &latePost{Driver: fe.Outbox.Driver, db: fe.Outbox.Store.DB, text: "the prompt"}
				fe.Outbox.Driver = late
			})
			id, _ := f.started(t)
			got := f.refuseAgentCommands(t, f.conv(id), tc.take(f))
			late.mu.Lock()
			held, expired := late.held, late.expired
			late.mu.Unlock()
			if !held || expired {
				t.Fatalf("the prompt was held %v, let go without a later row %v; want held until one", held, expired)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
