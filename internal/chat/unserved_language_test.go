package chat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestUnservedCommandsFollowInstanceLanguage(t *testing.T) {
	const japanese = "この hataori インスタンスはこのチャンネルを担当していないため、何も実行していません。担当するボットのコマンドを使用してください。"
	for _, language := range []struct {
		name, instance, served, person, foreign, want string
	}{
		{"default", "", "", "", "", notServed},
		{"English", "en", "", "", "", notServed},
		{"Japanese", "ja", "", "", "", japanese},
		{"unrelated Japanese scope", "", "ja", "", "", notServed},
		{"unrelated English scope", "ja", "en", "", "", japanese},
		{"private Japanese preference", "en", "", "ja", "", notServed},
		{"private English preference", "ja", "", "en", "", japanese},
		{"other client Japanese scope", "en", "", "", "ja", notServed},
		{"other client English scope", "ja", "", "", "en", japanese},
		{"invalid instance fallback", "fr", "", "", "", notServed},
	} {
		for _, conv := range []surface.Conversation{
			{Channel: "unserved"},
			{Channel: "unserved", Thread: "ordinary-thread"},
		} {
			t.Run(language.name+"/"+conv.Thread, func(t *testing.T) {
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.Language = language.instance
					fe.Scopes[channel] = Scope{Enabled: true, Language: language.served}
					// Another client's scope can share this unserved channel's opaque key.
					fe.Languages = map[string]string{channel: language.served, conv.Channel: language.foreign}
					fe.People = people.New([]people.Person{{Name: "owner", Language: language.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
					fe.API = func(control.Caller) control.API {
						t.Fatal("an unserved command reached the core API")
						return nil
					}
				})
				scopeCount, coreScopeCount := len(f.fe.Scopes), len(f.core.Scopes)
				commands := []surface.Command{}
				for i, name := range []string{newCommand, stopCommand, statusCommand, dashboardCommand, attachCommand, agentCommand, "unknown"} {
					c := f.command(conv, fake.Person(owner), fmt.Sprintf("unserved-%d", i), name)
					commands = append(commands, c)
					f.fe.Command(c) // Duplicate delivery must not queue or log again.
				}
				for _, c := range []surface.Command{
					{Conv: conv, Author: fake.Person(owner), ID: "no-reply", Name: newCommand},
					{Conv: conv, Author: fake.Bot("bot"), ID: "bot", Name: newCommand, Reply: &surface.MessageRef{Conv: conv, ID: "bot"}},
				} {
					f.fe.Command(c)
				}
				f.settled(t, conv)
				for _, c := range commands {
					if got := answersTo(f.driver, conv, c); len(got) != 1 || got[0] != language.want {
						t.Errorf("/%s answered %q, want exactly one %q", c.Name, got, language.want)
					}
				}
				if got := f.log.lines(); len(got) != len(commands)+1 {
					t.Errorf("log = %q, want one ignored-command line per command and one for no-reply", got)
				} else {
					for _, line := range got {
						if !strings.Contains(line, "command ignored") || !strings.Contains(line, "this instance does not serve the channel") {
							t.Errorf("unexpected ignored-command log: %s", line)
						}
					}
				}
				for _, query := range []struct {
					sql  string
					want int
				}{
					{`SELECT count(*) FROM chat_notices`, len(commands)},
					{`SELECT count(*) FROM chat_outbox WHERE event = 0`, len(commands)},
					{`SELECT count(*) FROM threads`, 0},
					{`SELECT count(*) FROM sessions`, 0},
					{`SELECT count(*) FROM links`, 0},
				} {
					var got int
					if err := f.fe.Outbox.Store.DB.QueryRow(query.sql).Scan(&got); err != nil {
						t.Fatal(err)
					}
					if got != query.want {
						t.Errorf("%s = %d, want %d", query.sql, got, query.want)
					}
				}
				if len(f.fe.Scopes) != scopeCount || len(f.core.Scopes) != coreScopeCount {
					t.Error("an unserved command created a scope")
				}
				if got := f.runner.all(); len(got) != 0 {
					t.Errorf("started agents: %+v", got)
				}
				if got := f.driver.Calls(conv); len(got) != len(commands)+1 {
					t.Errorf("surface calls = %+v, want only command answers and the marker", got)
				}
			})
		}
	}
}
