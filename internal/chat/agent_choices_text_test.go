package chat

import (
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface/fake"
)

// agentChoicesNames are opaque agent names: plain, Unicode, template-like,
// markup-like and multi-line, in an order that is not sorted.
var agentChoicesNames = []string{
	"zeta-agent",
	"代替エージェント",
	"{{.agent}}",
	"alpha",
	"{{.header}} {{if .x}}<a & b>{{end}}",
	"two\nlines",
}

func TestAgentChoicesTextListsEveryNameInOrder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		names  []string
		en, ja string
	}{
		{"one", []string{"fallback-agent"},
			"Agents this thread can switch to:\n- fallback-agent",
			"このスレッドで切り替えられるエージェント:\n・fallback-agent"},
		{"opaque", agentChoicesNames,
			"Agents this thread can switch to:\n- zeta-agent\n- 代替エージェント\n- {{.agent}}\n- alpha\n- {{.header}} {{if .x}}<a & b>{{end}}\n- two\nlines",
			"このスレッドで切り替えられるエージェント:\n・zeta-agent\n・代替エージェント\n・{{.agent}}\n・alpha\n・{{.header}} {{if .x}}<a & b>{{end}}\n・two\nlines"},
		{"reversed", []string{"alpha", "zeta-agent"},
			"Agents this thread can switch to:\n- alpha\n- zeta-agent",
			"このスレッドで切り替えられるエージェント:\n・alpha\n・zeta-agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			supplied := append([]string(nil), tc.names...)
			for _, language := range []struct{ name, want string }{{"en", tc.en}, {"ja", tc.ja}} {
				got, err := agentChoicesText(language.name, tc.names, true)
				if err != nil {
					t.Fatal(err)
				}
				if got != language.want {
					t.Errorf("%s:\ngot  %q\nwant %q", language.name, got, language.want)
				}
			}
			if strings.Join(tc.names, "\x00") != strings.Join(supplied, "\x00") {
				t.Errorf("the supplied list changed to %q", tc.names)
			}
		})
	}
}

// Each supplied name is shown exactly once, after the names before it, and
// nothing else is listed: not the thread's current agent, not a default.
func TestAgentChoicesTextShowsOnlyTheSuppliedNames(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		got, err := agentChoicesText(language, agentChoicesNames, true)
		if err != nil {
			t.Fatal(err)
		}
		header, _ := agentChoicesText(language, []string{"x"}, true)
		header, _, _ = strings.Cut(header, "\n")
		rest, ok := strings.CutPrefix(got, header+"\n")
		if !ok {
			t.Fatalf("%s: %q does not start with the header %q", language, got, header)
		}
		bullet := map[string]string{"en": "- ", "ja": "・"}[language]
		for i, name := range agentChoicesNames {
			line := bullet + name
			if i < len(agentChoicesNames)-1 {
				line += "\n"
			}
			var found bool
			if rest, found = strings.CutPrefix(rest, line); !found {
				t.Fatalf("%s: name %d %q is not next in %q", language, i, name, got)
			}
		}
		if rest != "" {
			t.Errorf("%s: %q follows the supplied names", language, rest)
		}
		for _, name := range agentChoicesNames {
			if n := strings.Count(got, name); n != 1 {
				t.Errorf("%s: %q appears %d times", language, name, n)
			}
		}
	}
}

// A known empty list is said to be empty, in each language; it is not the
// header of a list.
func TestAgentChoicesTextKnownEmpty(t *testing.T) {
	for _, names := range [][]string{nil, {}} {
		for _, language := range []struct{ name, want string }{
			{"en", "There is no agent this thread can switch to."},
			{"ja", "このスレッドで切り替えられるエージェントはありません。"},
		} {
			got, err := agentChoicesText(language.name, names, true)
			if err != nil {
				t.Fatal(err)
			}
			if got != language.want {
				t.Errorf("%s %#v: got %q, want %q", language.name, names, got, language.want)
			}
		}
	}
}

// Unknown eligibility is an error and no text, whatever list comes with
// it: it is never shown as an empty list, nor as a list.
func TestAgentChoicesTextUnknownIsAnError(t *testing.T) {
	for _, names := range [][]string{nil, {}, {"fallback-agent"}, agentChoicesNames} {
		for _, language := range []string{"en", "ja", ""} {
			got, err := agentChoicesText(language, names, false)
			if !errors.Is(err, errAgentChoicesUnknown) || got != "" {
				t.Errorf("%q %#v: got %q, %v; want no text and the unknown error", language, names, got, err)
			}
		}
	}
}

func TestAgentChoicesTextRejectsInvalidLanguages(t *testing.T) {
	for _, language := range []string{"", "JA", "fr", "en-US"} {
		for _, names := range [][]string{nil, {"fallback-agent"}} {
			got, err := agentChoicesText(language, names, true)
			if err == nil || got != "" {
				t.Errorf("%q %#v: got %q, %v; want no text and an error", language, names, got, err)
			}
		}
	}
}

// Composing the list calls no API, switches nothing, stores nothing and
// posts nothing; /agent afterwards still answers with the current agent
// as before.
func TestAgentChoicesTextHasNoSideEffects(t *testing.T) {
	f := newFront(t, workspaces{})
	api := f.fe.API
	var calls int
	f.fe.API = func(c control.Caller) control.API {
		calls++
		return api(c)
	}
	id, _ := f.started(t)
	conv := f.conv(id)
	f.settled(t, conv, chanConv)
	before := f.rowsOf(t)
	threadCalls, channelCalls := len(f.driver.Calls(conv)), len(f.driver.Calls(chanConv))
	apiCalls := calls
	for _, language := range []string{"en", "ja"} {
		for _, known := range []bool{true, false} {
			agentChoicesText(language, agentChoicesNames, known)
			agentChoicesText(language, nil, known)
		}
	}
	if calls != apiCalls {
		t.Errorf("%d API calls, want none", calls-apiCalls)
	}
	if after := f.rowsOf(t); after != before {
		t.Errorf("rows changed:\n%s\nwant\n%s", after, before)
	}
	if n := len(f.driver.Calls(conv)); n != threadCalls {
		t.Errorf("%d surface calls in the thread, want none", n-threadCalls)
	}
	if n := len(f.driver.Calls(chanConv)); n != channelCalls {
		t.Errorf("%d surface calls in the channel, want none", n-channelCalls)
	}
	if h := f.runner.handed(); len(h) != 0 {
		t.Errorf("handed %q to the agent", h)
	}
	c := f.command(conv, fake.Person(owner), "a1", agentCommand)
	want := agentStatus(control.ThreadInfo{ID: id, Agent: "agent"}) + "\n\n" + choicesUnavailableEnglish
	var got []string
	waitFor(t, "the /agent answer", func() bool { got = answersTo(f.driver, conv, c); return len(got) > 0 })
	if len(got) != 1 || got[0] != want {
		t.Errorf("/agent answered %q, want %q", got, want)
	}
}
