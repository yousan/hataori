package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// All host names, URLs and identities in these tests are isolated fixtures.
type selectedLink struct {
	url  string
	err  error
	ways []control.Way
}

func (s *selectedLink) NewLink(_ context.Context, _ string, way control.Way) (string, error) {
	s.ways = append(s.ways, way)
	return s.url, s.err
}

func TestDashboardLocalGuidanceKeepsThePersonalLinkAndCompletion(t *testing.T) {
	for _, host := range []string{"fixture-instance", "", "invalid\nhost"} {
		t.Run(host, func(t *testing.T) {
			var d *finishingDriver
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				d = &finishingDriver{Driver: fe.Driver.(*fake.Driver)}
				fe.Driver, fe.SignInHost = d, host
			})
			l := &selectedLink{url: "http://127.0.0.1:7466/signin#t=" + testToken}
			f.core.SignIn = l
			c := f.command(chanConv, fake.Person(owner), "local", dashboardCommand)
			f.fe.Command(c)
			direct, _ := f.driver.OpenDirect(context.Background(), owner)
			p := postsIn(f.driver, direct)
			if len(p) != 1 || len(l.ways) != 1 || l.ways[0] != "" || len(d.finishes) != 2 {
				t.Fatal("local request did not mint and deliver once, then finish without resending")
			}
			text := p[0]
			for _, want := range []string{l.url, "works once", "short while", "another computer or phone", "Open this URL"} {
				if !strings.Contains(text, want) {
					t.Errorf("missing private guidance %q", want)
				}
			}
			if host == "fixture-instance" {
				if !strings.Contains(text, "instance host fixture-instance") {
					t.Error("actual fixture host missing")
				}
			} else if !strings.Contains(text, "host name is unavailable") || strings.Contains(text, "invalid\nhost") {
				t.Error("unknown host was invented or unsafe metadata displayed")
			}
			if len(postsIn(f.driver, chanConv)) != 0 || strings.Contains(strings.Join(f.log.lines(), "\n"), "fixture-instance") {
				t.Fatal("host or link escaped the private message")
			}
		})
	}
}

func TestDashboardGuidancePreservesExplicitWebSelection(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.SignInWay, fe.SignInHost = control.WayWeb, "fixture-instance" })
	l := &selectedLink{url: "https://dashboard.example/signin#t=" + testToken}
	f.core.SignIn = l
	f.command(chanConv, fake.Person(owner), "web", dashboardCommand)
	direct, _ := f.driver.OpenDirect(context.Background(), owner)
	p := postsIn(f.driver, direct)
	if len(l.ways) != 1 || l.ways[0] != control.WayWeb || len(p) != 1 || !strings.Contains(p[0], l.url) || strings.Contains(p[0], "fixture-instance") {
		t.Fatal("explicit remote selection was replaced or mislabeled")
	}
}

func TestDashboardSetupHelpUsesTheSamePrivateRouteWithoutMinting(t *testing.T) {
	for _, words := range []bool{false, true} {
		f := newFront(t, workspaces{})
		l := &selectedLink{}
		f.core.SignIn = l
		if words {
			in := f.deliver(chanConv, fake.Person(owner), "!go dashboard help")
			f.fe.Message(in)
		} else {
			c := f.command(chanConv, fake.Person(owner), "help", dashboardCommand, surface.Arg{Name: "action", Value: "help"})
			f.fe.Command(c)
		}
		direct, _ := f.driver.OpenDirect(context.Background(), owner)
		p := postsIn(f.driver, direct)
		if len(l.ways) != 0 || len(p) != 1 || len(postsIn(f.driver, chanConv)) != 0 {
			t.Fatal("help minted a link, started work or used a public response")
		}
		for _, want := range []string{"config/hataori.json", `"listen": "127.0.0.1:7466"`, "preserving any existing dashboard.web", "!go dashboard help", "hataori signin", "again to check the selected listener"} {
			if !strings.Contains(p[0], want) {
				t.Errorf("missing setup step %q", want)
			}
		}
	}
}

func TestDashboardWrongListenerAndRejectedHelpAreSafe(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		f := newFront(t, workspaces{}, func(fe *FrontEnd) {
			fe.SignInWay, fe.SignInHost = control.WayWeb, "fixture-private-host"
			if rejected {
				fe.Driver = echoing{fe.Driver.(*fake.Driver)}
			}
		})
		l := &selectedLink{err: errors.New("fixture-private-host https://private.example/signin#t=" + testToken)}
		f.core.SignIn = l
		c := f.command(chanConv, fake.Person(owner), "wrong-listener", dashboardCommand)
		f.fe.Command(c)
		if len(l.ways) != 1 || l.ways[0] != control.WayWeb {
			t.Fatal("wrong listener silently rerouted")
		}
		logs := strings.Join(f.log.lines(), "\n")
		if strings.Contains(logs, testToken) || strings.Contains(logs, "fixture-private-host") || strings.Contains(logs, "private.example") {
			t.Fatal("raw creation error logged")
		}
		if rejected {
			f.settled(t, chanConv)
			var answers int
			for _, p := range f.driver.Calls(chanConv) {
				if p.Op != fake.OpPost || p.Message.ReplyTo == nil {
					continue
				}
				answers++
				if !strings.Contains(p.Message.Text, "Allow direct messages") || strings.Contains(p.Message.Text, "config/") || strings.Contains(p.Message.Text, "fixture-private-host") || strings.Contains(p.Message.Text, "http") {
					t.Fatal("unsafe public fallback")
				}
			}
			if answers != 1 {
				t.Fatalf("fallbacks=%d", answers)
			}
		} else {
			direct, _ := f.driver.OpenDirect(context.Background(), owner)
			p := postsIn(f.driver, direct)
			if len(p) != 1 || !strings.Contains(p[0], "selected dashboard listener") || strings.Contains(p[0], "http") {
				t.Fatal("unavailable listener advertised a link")
			}
		}
	}
}

func TestDashboardGuidanceDoesNotGrantARecognizedNonOwner(t *testing.T) {
	f := newFront(t, workspaces{})
	l := &selectedLink{url: "http://127.0.0.1:7466/signin#t=" + testToken}
	f.core.SignIn = l
	// hook is explicitly allowed in this scope, but is not the owner.
	f.command(chanConv, fake.Person(hook), "non-owner", dashboardCommand)
	f.settled(t, chanConv)
	if len(l.ways) != 0 {
		t.Fatal("a named scope member received dashboard authority")
	}
	direct, _ := f.driver.OpenDirect(context.Background(), hook)
	if len(postsIn(f.driver, direct)) != 0 {
		t.Fatal("non-owner received an owner link")
	}
}

func TestDashboardHelpDoesNotInventAnUnprefixedSlashCommand(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Driver.(*fake.Driver).SetLimits(surface.Limits{Commands: true})
	})
	f.command(chanConv, fake.Person(owner), "slash-help", dashboardCommand, surface.Arg{Name: "action", Value: "help"})
	direct, _ := f.driver.OpenDirect(context.Background(), owner)
	p := postsIn(f.driver, direct)
	if len(p) != 1 || strings.Contains(p[0], "/dashboard") || !strings.Contains(p[0], "this bot's dashboard command with action set to help") {
		t.Fatal("help invented a slash name instead of preserving the invoking bot's routing")
	}
}
