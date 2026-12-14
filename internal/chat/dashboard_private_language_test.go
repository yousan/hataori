package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// privateTextStub is the core for one caller, with the sign-in link and the
// setup reply replaced by fixtures.
type privateTextStub struct {
	control.API
	b     privateBranch
	links *atomic.Int32
}

func (s privateTextStub) SignInLink(context.Context, control.Way) (string, error) {
	s.links.Add(1)
	return s.b.link, s.b.linkErr
}

func (s privateTextStub) DashboardSetup(context.Context, control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	return s.b.setup, s.b.setupErr
}

// privateBranch is one existing branch that answers the requester in their
// direct conversation with setup help, private-route help or the link.
type privateBranch struct {
	name     string
	help     bool // `dashboard help`, else a plain sign-in request
	link     string
	linkErr  error
	setup    control.DashboardSetupStatus
	setupErr error
	host     string
	isLink   bool // the personal link message
	want     func(f *FrontEnd, language string, commands bool) string
}

func wrapped(id string) func(*FrontEnd, string, bool) string {
	return func(f *FrontEnd, language string, _ bool) string {
		w := linkWrapperText[id].en
		if language == "ja" {
			w = linkWrapperText[id].ja
		}
		return w + wantDashboardSetupHelp(f, language)
	}
}

func linkMessage(branch, link, host string) func(*FrontEnd, string, bool) string {
	return func(_ *FrontEnd, language string, _ bool) string {
		return wantDashboardLinkText(language, branch, link, host)
	}
}

var (
	privateLocalLink = "http://127.0.0.1:7466/signin#t=" + linkLanguageMarker
	privateWebLink   = "https://dash.example/signin#t=" + linkLanguageMarker
)

var privateBranches = []privateBranch{
	{name: "setup-help", help: true, setupErr: control.ErrNotSupported,
		want: func(f *FrontEnd, language string, _ bool) string { return wantDashboardSetupHelp(f, language) }},
	{name: "private-route-help", help: true, setup: control.DashboardSetupStatus{State: "help", Message: setupBackendMessage},
		want: func(_ *FrontEnd, language string, commands bool) string {
			return setupBackendMessage + "\n\n" + wantDashboardPrivateRouteHelp(language) + setupActionsText(language, commands)
		}},
	{name: "no-dashboard", linkErr: control.ErrNoDashboard, want: wrapped(linkNoDashboard)},
	{name: "listener-unavailable", linkErr: errors.New("bind failed " + linkLanguageMarker), want: wrapped(linkListenerUnavailable)},
	{name: "invalid-url", link: "ftp://dash.example/signin#t=" + linkLanguageMarker, want: wrapped(linkInvalidURL)},
	{name: "link-loopback-host", link: privateLocalLink, host: "fixture-instance", isLink: true,
		want: linkMessage("host", privateLocalLink, "fixture-instance")},
	{name: "link-loopback-unknown-host", link: privateLocalLink, isLink: true,
		want: linkMessage("unknown", privateLocalLink, "")},
	{name: "link-web", link: privateWebLink, host: "fixture-instance", isLink: true,
		want: linkMessage("web", privateWebLink, "fixture-instance")},
}

// The generic hint answered in the conversation when private help cannot
// be delivered. This English reference carries no private help.
const dashboardHelpNotDelivered = "Dashboard help could not be delivered privately. Allow direct messages and try the dashboard command again."

type privateLanguage struct {
	name, instance, person, scope string
	private, public               string
}

// runPrivateText drives every private branch on a command surface and a
// text-trigger surface, delivered and refused, for each language setting.
func runPrivateText(t *testing.T, langs []privateLanguage) {
	for _, lang := range langs {
		for _, commands := range []bool{true, false} {
			for _, refuse := range []bool{false, true} {
				for _, b := range privateBranches {
					t.Run(fmt.Sprintf("%s/commands=%t/refused=%t/%s", lang.name, commands, refuse, b.name), func(t *testing.T) {
						var links, attempts atomic.Int32
						f := newFront(t, workspaces{}, func(fe *FrontEnd) {
							fe.Driver.(*fake.Driver).SetLimits(surface.Limits{Commands: commands})
							fe.Driver = countingDirect{Driver: fe.Driver.(*fake.Driver), refuse: refuse, attempts: &attempts}
							fe.SignInHost = b.host
						})
						f.fe.Language = lang.instance
						f.fe.People = people.New([]people.Person{{Name: "owner", Language: lang.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
						f.fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
						core := f.fe.API
						f.fe.API = func(c control.Caller) control.API {
							return privateTextStub{API: core(c), b: b, links: &links}
						}
						if commands {
							var args []surface.Arg
							if b.help {
								args = []surface.Arg{{Name: "action", Value: "help"}}
							}
							f.command(chanConv, fake.Person(owner), "private-lang", dashboardCommand, args...)
						} else {
							text := "!go dashboard"
							if b.help {
								text += " help"
							}
							f.deliver(chanConv, fake.Person(owner), text)
						}
						f.settled(t, chanConv)

						var answers []string
						for _, call := range f.driver.Calls(chanConv) {
							if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
								answers = append(answers, call.Message.Text)
							}
						}
						direct := postsIn(f.driver, f.dm())
						if n := attempts.Load(); n != 1 {
							t.Fatalf("direct message attempts=%d, want one", n)
						}
						wantLinks := int32(1)
						if b.help {
							wantLinks = 0
						}
						if n := links.Load(); n != wantLinks {
							t.Fatalf("SignInLink calls=%d, want %d", n, wantLinks)
						}
						if refuse {
							// Only the existing generic hint, in the conversation.
							hint := dashboardHelpNotDelivered
							if lang.public == "ja" {
								hint = "ダッシュボードの案内を非公開で配信できませんでした。ダイレクトメッセージを許可し、dashboard コマンドをもう一度実行してください。"
							}
							if b.isLink {
								hint = linkWrapperText[linkDMFailed].en
								if lang.public == "ja" {
									hint = linkWrapperText[linkDMFailed].ja
								}
							}
							if len(direct) != 0 || len(answers) != 1 || answers[0] != hint {
								t.Fatalf("direct=%q answers=%q\nwant only %q", direct, answers, hint)
							}
						} else {
							want := b.want(f.fe, lang.private, commands)
							if len(answers) != 0 || len(direct) != 1 || direct[0] != want {
								t.Fatalf("answers=%q direct=%q\nwant %q", answers, direct, want)
							}
							// In English the help is dashboardSetupHelp or
							// dashboardPrivateRouteHelp itself (want); the link
							// message is today's formatter's, byte for byte.
							if lang.private == "en" && b.isLink {
								if old, ok := f.fe.dashboardLinkText(b.link); !ok || direct[0] != old {
									t.Fatalf("English link message differs from today's:\n got %q\nwant %q", direct[0], old)
								}
							}
							if b.isLink && strings.Count(direct[0], b.link) != 1 {
								t.Fatalf("the link is shown %d times, want once", strings.Count(direct[0], b.link))
							}
						}
						assertNoLinkMarker(t, f)
					})
				}
			}
		}
	}
}

// For a Japanese requester every private text is Japanese; with no
// preference every byte is today's English.
func TestDashboardPrivateHelpAndLinkLanguage(t *testing.T) {
	runPrivateText(t, []privateLanguage{
		{"none", "", "", "", "en", "en"},
		{"instance-ja", "ja", "", "", "ja", "ja"},
		{"person-ja", "en", "ja", "", "ja", "en"},
	})
}

// Private help and the personal link follow the requester, never the
// channel they asked in; failed-delivery hints follow the channel.
func TestDashboardPrivateTextFollowsTheRequesterNotTheChannel(t *testing.T) {
	runPrivateText(t, []privateLanguage{
		{"person-ja-channel-en", "", "ja", "en", "ja", "en"},
		{"person-en-channel-ja", "", "en", "ja", "en", "ja"},
	})
}
