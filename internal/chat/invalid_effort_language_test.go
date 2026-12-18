package chat

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type effortRefusalWorkspaces struct {
	workspaces
	made int
}

func (w *effortRefusalWorkspaces) Make(ctx context.Context, id control.ThreadID, repo string, placed func(core.Placement) error) (string, error) {
	w.made++
	return w.workspaces.Make(ctx, id, repo, placed)
}

// Both command and textual starts use the refusing scope's language. Values
// are quoted once, remain literal, and never change delivery or start work.
func TestInvalidEffortRefusalLanguage(t *testing.T) {
	for _, lang := range []struct {
		name, instance, scope string
		japanese              bool
	}{
		{name: "default"},
		{name: "English", scope: "en"},
		{name: "Japanese scope", scope: "ja", japanese: true},
		{name: "Japanese instance", instance: "ja", japanese: true},
		{name: "English override", instance: "ja", scope: "en"},
	} {
		for _, route := range []string{"native", "trigger", "textual new"} {
			for _, effort := range []string{"extreme", "{{.efforts}}", `強度"\{{.effort}}`} {
				t.Run(lang.name+"/"+route+"/"+effort, func(t *testing.T) {
					f := newFront(t, workspaces{}, func(fe *FrontEnd) {
						fe.Language = lang.instance
						fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
						fe.Scopes["english"] = Scope{Enabled: true, Language: "en"}
						fe.Scopes["elsewhere"] = Scope{Enabled: true, Language: "ja"}
					})
					limits := f.driver.Limits()
					limits.Commands = route == "native"
					f.driver.SetLimits(limits)
					ws := &effortRefusalWorkspaces{}
					f.core.Workspaces = ws
					f.core.Scopes["english"] = core.Scope{Enabled: true, Owner: "chat"}
					convs := []surface.Conversation{chanConv, {Channel: "english"}}
					for _, conv := range convs {
						var reply surface.MessageRef
						var triggerKey string
						var redeliver func()
						if route == "native" {
							args := append(newArgs("do it"), surface.Arg{Name: "effort", Value: effort})
							c := f.command(conv, fake.Person(owner), "invalid-effort", newCommand, args...)
							reply, triggerKey = *c.Reply, commandKey+c.ID
							redeliver = func() { f.fe.Command(c) }
						} else {
							prefix := "!go "
							if route == "textual new" {
								prefix += "new "
							}
							in := f.deliver(conv, fake.Person(owner), prefix+"repo:https://example.com/r.git effort:"+effort+" do it")
							reply, triggerKey = in.Ref, in.Ref.ID
							redeliver = func() { f.fe.Message(in) }
						}
						var n int
						if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT rowid FROM chat_triggers WHERE client = 'chat' AND channel = ? AND message = ?`, conv.Channel, triggerKey).Scan(&n); err != nil {
							t.Fatal(err)
						}
						redeliver()
						waitFor(t, "the refusal", func() bool {
							_, sent, err := f.fe.Outbox.Sent(context.Background(), 0, n)
							return err == nil && sent
						})
						redeliver() // also deduplicated after the original has been sent
						marker := uint64(1<<40 + n)
						if err := f.fe.Outbox.Write(context.Background(), row(marker, 0, conv, "marker")); err != nil {
							t.Fatal(err)
						}
						waitFor(t, "the marker", func() bool {
							_, sent, err := f.fe.Outbox.Sent(context.Background(), marker, 0)
							return err == nil && sent
						})
						want := "Nothing was started: effort " + strconv.Quote(effort) + " is not one of " + strings.Join(Efforts, ", ") + "."
						if conv == chanConv && lang.japanese {
							want = "何も開始していません。推論の強度 " + strconv.Quote(effort) + " は " + strings.Join(Efforts, ", ") + " のいずれでもありません。"
						}
						var posts []fake.Call
						for _, call := range f.driver.Calls(conv) {
							if call.Op == fake.OpOpenThread {
								t.Fatal("refusal opened a chat thread")
							}
							if call.Op == fake.OpPost {
								posts = append(posts, call)
							}
						}
						if len(posts) != 2 || posts[1].Message.Text != "marker" {
							t.Fatalf("posts = %+v, want one refusal and the marker", posts)
						}
						got := posts[0]
						if got.Message.Text != want || got.Message.ReplyTo == nil || *got.Message.ReplyTo != reply || got.Key != fmt.Sprintf("0.%d", n) {
							t.Errorf("refusal = %+v; want text %q, reply %+v, key 0.%d", got, want, reply, n)
						}
					}
					var refusals, work int
					if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE event = 0`).Scan(&refusals); err != nil {
						t.Fatal(err)
					}
					if refusals != 2 {
						t.Errorf("%d refusal rows, want one per scope", refusals)
					}
					if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT (SELECT count(*) FROM threads) + (SELECT count(*) FROM workspaces) + (SELECT count(*) FROM inbox) + (SELECT count(*) FROM events WHERE kind = 'input')`).Scan(&work); err != nil {
						t.Fatal(err)
					}
					if work != 0 || ws.made != 0 || len(f.runner.all()) != 0 || len(f.runner.handed()) != 0 {
						t.Fatalf("refusal created work: rows=%d, workspaces=%d, starts=%+v, inputs=%v", work, ws.made, f.runner.all(), f.runner.handed())
					}
				})
			}
		}
	}
}
