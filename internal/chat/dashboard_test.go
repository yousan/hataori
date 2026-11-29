package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

const testToken = "tok-0123456789abcdef0123456789abcdef"

// links makes sign-in links and counts them.
type links struct {
	mu sync.Mutex
	n  int
}

type finishingDriver struct {
	*fake.Driver
	finishes []surface.MessageRef
	err      error
}

func (d *finishingDriver) FinishCommand(_ context.Context, ref surface.MessageRef) error {
	d.finishes = append(d.finishes, ref)
	return d.err
}

func TestDashboardDeliveryFinishesWithoutResending(t *testing.T) {
	for _, conv := range []surface.Conversation{chanConv, {Channel: channel, Thread: "thread"}} {
		t.Run(conv.Thread, func(t *testing.T) {
			var d *finishingDriver
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				d = &finishingDriver{Driver: fe.Driver.(*fake.Driver), err: errors.New("cleanup failed")}
				fe.Driver = d
			})
			l := &links{}
			f.core.SignIn = l
			c := f.command(conv, fake.Person(owner), "finish", dashboardCommand)
			if len(d.finishes) != 1 || d.finishes[0] != *c.Reply {
				t.Fatal("delivery did not dismiss the command response")
			}
			d.err = nil
			old := f.fe
			f.fe = &FrontEnd{Name: old.Name, Driver: old.Driver, People: old.People, Log: old.Log,
				Outbox: old.Outbox, Scopes: old.Scopes, API: old.API}
			f.fe.Command(c) // cleanup alone retries after front-end restart
			f.fe.Command(c)
			if l.made() != 1 || len(d.finishes) != 3 {
				t.Fatalf("links=%d cleanup calls=%d", l.made(), len(d.finishes))
			}
			direct, err := f.driver.OpenDirect(context.Background(), owner)
			if err != nil {
				t.Fatal(err)
			}
			if got := postsIn(f.driver, direct); len(got) != 1 {
				t.Fatalf("direct posts=%d, want one", len(got))
			}
			if got := postsIn(f.driver, conv); len(got) != 0 {
				t.Fatalf("unexpected channel posts: %d", len(got))
			}
		})
	}
}

type failedLinks struct{}

func (failedLinks) NewLink(context.Context, string, control.Way) (string, error) {
	return "", errors.New("fixture link creation failure")
}

func TestDashboardFailuresAnswerTheRequester(t *testing.T) {
	for _, tc := range []struct{ name, who, want string }{
		{"denied", outsider, "You may not sign in"},
		{"missing", owner, "has no dashboard"},
		{"creation", owner, "selected dashboard listener"},
		{"dm", owner, "direct message could not be sent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{})
			switch tc.name {
			case "creation":
				f.core.SignIn = failedLinks{}
			case "dm":
				f.core.SignIn = &links{}
				f.fe.Driver = echoing{f.driver}
			}
			c := f.command(chanConv, fake.Person(tc.who), "failure", dashboardCommand)
			f.fe.Command(c)
			if tc.name == "missing" || tc.name == "creation" {
				direct, _ := f.driver.OpenDirect(context.Background(), tc.who)
				p := postsIn(f.driver, direct)
				if len(p) != 1 || !strings.Contains(p[0], tc.want) || !strings.Contains(p[0], "config/hataori.json") || len(postsIn(f.driver, chanConv)) != 0 {
					t.Fatal("missing setup did not yield one private, actionable result")
				}
				return
			}
			f.settled(t, chanConv)
			n := 0
			for _, call := range f.driver.Calls(chanConv) {
				if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
					n++
					if *call.Message.ReplyTo != *c.Reply || !strings.Contains(call.Message.Text, tc.want) || strings.Contains(call.Message.Text, testToken) {
						t.Fatal("failure did not answer only the original requester safely")
					}
				}
			}
			if n != 1 {
				t.Fatalf("answers=%d, want one", n)
			}
		})
	}
}

func (l *links) NewLink(context.Context, string, control.Way) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.n++
	return "https://dash.example/signin#t=" + testToken, nil
}

func (l *links) made() int { l.mu.Lock(); defer l.mu.Unlock(); return l.n }

// echoing is a service whose refusal of a direct message repeats what was
// posted.
type echoing struct{ *fake.Driver }

func (e echoing) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	if strings.HasPrefix(conv.Channel, "direct") {
		return surface.MessageRef{}, fmt.Errorf("the service refused the content %q", m.Text)
	}
	return e.Driver.Post(ctx, conv, key, m)
}

// A direct message the service refuses: the error is logged without the
// link or its token.
func TestAFailedLinkMessageLogsNoToken(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.Driver = echoing{fe.Driver.(*fake.Driver)} })
	f.core.SignIn = &links{}
	f.command(chanConv, fake.Person(owner), "d1", dashboardCommand)
	logs := strings.Join(f.log.lines(), "\n")
	if !strings.Contains(logs, "dashboard link: not sent") || strings.Contains(logs, testToken) {
		t.Fatalf("log:\n%s\nwant the failure, without the token", logs)
	}
}

// A message keeps what it was the first time: a text command edited into
// something else does nothing more, and input edited into a command is no
// command.
func TestAnEditedTextCommandStaysWhatItWas(t *testing.T) {
	f := newFront(t, workspaces{})
	l := &links{}
	f.core.SignIn = l
	id := f.runningThread(t) // a message in the thread is delivered into its turn
	th := f.conv(id)
	asked := f.deliver(th, fake.Person(owner), "!go dashboard")
	asked.Text = "please do it"
	f.fe.Message(asked)
	input := f.deliver(th, fake.Person(owner), "an input")
	input.Text = "!go dashboard"
	f.fe.Message(input)
	if n := l.made(); n != 1 {
		t.Fatalf("%d links, want the first command's only", n)
	}
	if got := strings.Join(f.runner.handed(), "; "); got != "deliver first input; deliver an input" {
		t.Fatalf("handed to the agent: %s", got)
	}
}
