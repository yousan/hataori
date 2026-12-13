package chat

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// stopReasons are core reasons the refusal puts in as they are, in either
// language: none, the core's own words, and text that looks like markup,
// a template or a second line.
var stopReasons = []string{
	"",
	"the window is in copy mode: the agent's window did not take the interrupt; the turn goes on",
	"{{.reason}} <@123> `code` *bold*",
	"コピーモードです",
	"first line\nsecond line.",
}

// With no language set anywhere, the reply to a refused Stop press is the
// words it was before the catalog (#2002), byte for byte, with the core's
// reason as it is.
func TestARefusedStopWithoutALanguageIsUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, reason := range stopReasons {
		for _, scope := range []string{channel, "unknown"} {
			if got, want := f.stopRefusedText(scope, reason), "Nothing was stopped: "+reason+"."; got != want {
				t.Errorf("%q in %q: %q, want %q", reason, scope, got, want)
			}
		}
	}
}

// With ja on the thread's scope the refusal is Japanese, around the core's
// reason as it is; another scope's language does not change it (#2002).
func TestARefusedStopFollowsItsScopesLanguage(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}}
	for _, reason := range stopReasons {
		if got, want := f.stopRefusedText(channel, reason), "何も停止しませんでした: "+reason+"。"; got != want {
			t.Errorf("%q in Japanese: %q, want %q", reason, got, want)
		}
		if got, want := f.stopRefusedText("c2", reason), "Nothing was stopped: "+reason+"."; got != want {
			t.Errorf("%q in another scope: %q, want %q", reason, got, want)
		}
	}
}

// A press of the Stop button the core refuses is answered in the language
// of the pressed thread's scope: Japanese where that scope says ja, English
// where only another scope does (#2002).
func TestARefusedStopPressIsAnsweredInItsScopesLanguage(t *testing.T) {
	reason := strings.TrimSuffix(strings.TrimPrefix(refused1095Text, "Nothing was stopped: "), ".")
	for _, c := range []struct {
		name   string
		scopes map[string]Scope
		want   string
	}{
		{"ja", map[string]Scope{channel: {Enabled: true, Language: "ja"}}, "何も停止しませんでした: " + reason + "。"},
		{"another scope ja", map[string]Scope{channel: {Enabled: true}, "c2": {Enabled: true, Language: "ja"}}, refused1095Text},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.Scopes = c.scopes })
			id := f.runningThread(t)
			conv := f.conv(id)
			f.core.Runner = refusedButtonStop{f.runner}
			var turn uint64
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT pos FROM events WHERE thread_id = ? AND kind = 'turn_started' ORDER BY pos DESC LIMIT 1`, int64(id)).Scan(&turn); err != nil {
				t.Fatal(err)
			}
			token := stopChoice(id, turn).Token
			press := surface.Selection{Ref: surface.MessageRef{Conv: conv, ID: "line-1"}, Author: fake.Person(owner), Token: token, Tokens: []string{token}}
			f.fe.Choice(press)
			waitFor(t, "the refusal", func() bool { return posts(f.driver, conv, c.want) == 1 })
			for _, call := range posts1095(f, conv) {
				if call.Message.Text == c.want && (call.Message.ReplyTo == nil || *call.Message.ReplyTo != press.Ref ||
					len(call.Message.Notify) != 1 || call.Message.Notify[0] != owner) {
					t.Fatalf("refusal did not answer and notify its presser: %+v", call.Message)
				}
			}
		})
	}
}
