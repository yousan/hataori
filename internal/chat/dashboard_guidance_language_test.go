package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Synthetic API inputs, not a capture of a chat service response.
const guidanceFailureMarker = "fixture-guidance-error-91c7"
const guidancePrivateText = "Private help https://dash.example/signin#t=fixture-private-token host=fixture-private-host"

type guidanceFailureDriver struct {
	*fake.Driver
	failure      string
	opens, sends int
}

func (d *guidanceFailureDriver) OpenDirect(ctx context.Context, who string) (surface.Conversation, error) {
	d.opens++
	if d.failure == "open" {
		return surface.Conversation{}, fmt.Errorf("%s: %s", guidanceFailureMarker, guidancePrivateText)
	}
	return d.Driver.OpenDirect(ctx, who)
}

func (d *guidanceFailureDriver) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	if strings.HasPrefix(conv.Channel, "direct") {
		d.sends++
		return surface.MessageRef{}, fmt.Errorf("%s: %s", guidanceFailureMarker, m.Text)
	}
	return d.Driver.Post(ctx, conv, key, m)
}

func TestDashboardGuidanceFailureFollowsChannelLanguage(t *testing.T) {
	const japanese = "ダッシュボードの案内を非公開で配信できませんでした。ダイレクトメッセージを許可し、dashboard コマンドをもう一度実行してください。"
	for _, lang := range []struct {
		name, instance, person, scope, want string
	}{
		{"requester-en-channel-ja", "", "en", "ja", japanese},
		{"requester-ja-channel-en", "", "ja", "en", dashboardHelpNotDelivered},
		{"none", "", "", "", dashboardHelpNotDelivered},
		{"explicit-en", "ja", "ja", "en", dashboardHelpNotDelivered},
		{"instance-ja-requester-en", "ja", "en", "", japanese},
	} {
		for _, commands := range []bool{false, true} {
			for _, failure := range []string{"open", "post"} {
				t.Run(fmt.Sprintf("%s/commands=%t/%s", lang.name, commands, failure), func(t *testing.T) {
					f := newFront(t, workspaces{})
					f.driver.SetLimits(surface.Limits{Commands: commands})
					driver := &guidanceFailureDriver{Driver: f.driver, failure: failure}
					f.fe.Driver = driver
					f.fe.Language = lang.instance
					f.fe.People = people.New([]people.Person{{Name: "owner", Language: lang.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
					f.fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
					api := f.fe.API
					f.fe.API = func(c control.Caller) control.API {
						return privateTextStub{API: api(c), b: privateBranch{setup: control.DashboardSetupStatus{State: "help", Message: guidancePrivateText}}}
					}
					var id string
					var redeliver func()
					if commands {
						c := f.command(chanConv, fake.Person(owner), "guidance-failure", dashboardCommand, surface.Arg{Name: "action", Value: "help"})
						id = c.ID
						redeliver = func() { f.fe.Command(c) }
					} else {
						in := f.deliver(chanConv, fake.Person(owner), "!go dashboard help")
						id = in.Ref.ID
						redeliver = func() { f.fe.Message(in) }
					}
					redeliver()
					f.settled(t, chanConv)
					var answers []string
					for _, call := range f.driver.Calls(chanConv) {
						if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
							answers = append(answers, call.Message.Text)
						}
					}
					if len(answers) != 1 || answers[0] != lang.want {
						t.Fatalf("answers=%q, want only %q", answers, lang.want)
					}
					wantSends := 0
					if failure == "post" {
						wantSends = 1
					}
					if driver.opens != 1 || driver.sends != wantSends || len(postsIn(f.driver, f.dm())) != 0 {
						t.Fatalf("private opens=%d sends=%d, want one open and %d failed sends, with no delivery", driver.opens, driver.sends, wantSends)
					}
					var receipts int
					if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`, f.fe.Name, channel, "dashboard-delivered:"+id).Scan(&receipts); err != nil {
						t.Fatal(err)
					}
					if receipts != 0 {
						t.Fatal("failed private delivery recorded a success receipt")
					}
					for _, text := range append(answers, strings.Join(f.log.lines(), "\n")) {
						for _, secret := range []string{"Private help", "https://", "fixture-private-token", "fixture-private-host", guidanceFailureMarker, "hataori connect"} {
							if strings.Contains(text, secret) {
								t.Errorf("private guidance escaped: %q", secret)
							}
						}
					}
				})
			}
		}
	}
}
