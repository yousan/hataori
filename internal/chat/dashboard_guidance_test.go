package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestDashboardPrivateDeviceHelp(t *testing.T) {
	for _, setup := range []bool{false, true} {
		for _, slash := range []bool{false, true} {
			for _, failure := range []string{"", "open", "post"} {
				t.Run(fmt.Sprintf("setup=%t/slash=%t/failure=%s", setup, slash, failure), func(t *testing.T) {
					f := newFront(t, workspaces{})
					f.driver.SetLimits(surface.Limits{Commands: slash})
					if setup {
						f.core.Setup = &dashboardsetup.Service{Read: func() ([]byte, error) {
							return []byte(`{"owner":"owner","people":[{"name":"owner","ids":["chat:owner-1"]}],"trigger":"!go","idle":"30m"}`), nil
						}}
					}
					l := &selectedLink{}
					f.core.SignIn = l
					switch failure {
					case "open":
						f.driver.Fail(fake.OpOpenDirect, 1, surface.ErrRefused)
					case "post":
						f.fe.Driver = echoing{f.driver}
					}
					if slash {
						f.command(chanConv, fake.Person(owner), "device-help", dashboardCommand, surface.Arg{Name: "action", Value: "help"})
					} else {
						f.deliver(chanConv, fake.Person(owner), "!go dashboard help")
					}
					if len(l.ways) != 0 {
						t.Fatal("help minted a sign-in link")
					}
					direct, err := f.driver.OpenDirect(context.Background(), owner)
					if err != nil {
						t.Fatal(err)
					}
					private := postsIn(f.driver, direct)
					if failure == "" {
						if len(private) != 1 || len(postsIn(f.driver, chanConv)) != 0 {
							t.Fatal("help did not use one private message")
						}
						if textUnits(private[0]) > 2000 {
							t.Fatal("private help exceeds a 2,000-character message")
						}
						for _, want := range []string{"This instance machine:", "Another computer:", "Phone:", "localhost refers to the device", "hataori connect", "root path on the instance machine", "SSH forwarding", "client computer running the SSH forward", "not a phone URL", "VPN", "internal HTTPS", "does not require phone SSH", "does not verify remote reachability", "no listener"} {
							if !strings.Contains(private[0], want) {
								t.Errorf("missing device guidance %q", want)
							}
						}
						if setup && !strings.Contains(private[0], "Apply saves an exact-source-version loopback setting") {
							t.Error("shipped setup instructions lost")
						}
					} else {
						f.settled(t, chanConv)
						var public []string
						for _, call := range f.driver.Calls(chanConv) {
							if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
								public = append(public, call.Message.Text)
							}
						}
						if len(private) != 0 || len(public) != 1 || !strings.Contains(public[0], "Allow direct messages") {
							t.Fatalf("failed private help: private=%q public=%q", private, public)
						}
						for _, text := range append(public, strings.Join(f.log.lines(), "\n")) {
							for _, secret := range []string{"hataori connect", "SSH", "VPN", "config/", "http"} {
								if strings.Contains(text, secret) {
									t.Errorf("private guidance escaped via failure: %q", secret)
								}
							}
						}
					}
				})
			}
		}
	}
}

func TestDashboardPrivateGuidanceMessageBudget(t *testing.T) {
	// Bound the complete message, including error prefixes and action hints,
	// for surfaces that accept at most 2,000 characters in a single post.
	const budget = 2000
	for _, slash := range []bool{false, true} {
		for _, path := range []string{"help", "missing", "listener", "url", "setup-error"} {
			t.Run(fmt.Sprintf("slash=%t/path=%s", slash, path), func(t *testing.T) {
				f := newFront(t, workspaces{})
				f.driver.SetLimits(surface.Limits{Commands: slash, MaxText: budget})
				var args []surface.Arg
				switch path {
				case "help":
					args = []surface.Arg{{Name: "action", Value: "help"}}
				case "listener":
					f.core.SignIn = &selectedLink{err: errors.New("fixture listener unavailable")}
				case "url":
					f.core.SignIn = &selectedLink{url: "not-a-listener-url"}
				case "setup-error":
					args = []surface.Arg{{Name: "action", Value: "help"}}
					f.core.Setup = &dashboardsetup.Service{Read: func() ([]byte, error) {
						return nil, errors.New("fixture config unavailable")
					}}
				}
				f.command(chanConv, fake.Person(owner), "budget", dashboardCommand, args...)
				direct, _ := f.driver.OpenDirect(context.Background(), owner)
				p := postsIn(f.driver, direct)
				if len(p) != 1 || !strings.Contains(p[0], "Phone:") {
					t.Fatal("missing private route guidance")
				}
				n := textUnits(p[0])
				t.Logf("complete private message: %d/%d units", n, budget)
				if n > budget {
					t.Fatalf("private guidance exceeds one message: %d > %d", n, budget)
				}
			})
		}
	}
}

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
			if len(p) != 1 || !strings.Contains(p[0], "selected dashboard listener") || strings.Contains(p[0], "://") {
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
