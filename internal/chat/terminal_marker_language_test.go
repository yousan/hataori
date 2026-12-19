package chat

import (
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// typedAtTerminalJA is the catalog's Japanese of thread.typed_at_terminal,
// the marker of a turn typed at the agent's terminal.
const typedAtTerminalJA = "（端末から入力）"

// terminalAnswer runs the final answer of a turn a person typed at the
// terminal in thread id, and returns the post made for it: the marker, a
// newline, then the answer.
func terminalAnswer(t *testing.T, f *front, id control.ThreadID, marker, text string) fake.Call {
	t.Helper()
	f.at(t, id, 0, "turn_started", map[string]any{"turn": 1, "by": "terminal"})
	f.at(t, id, 1, "text", map[string]any{"text": text, "final": true})
	want := marker + "\n" + text
	var got fake.Call
	waitFor(t, "the marked final answer", func() bool {
		got = fake.Call{}
		for _, c := range f.driver.Calls(f.conv(id)) {
			if c.Op == fake.OpPost && c.Message.Text == want {
				got = c
				return true
			}
		}
		return false
	})
	return got
}

// With no language set anywhere, the final answer of a turn typed at the
// terminal is posted as it was before the catalog (#3005), byte for byte:
// the English marker, a newline, then the answer.
func TestTypedAtTerminalMarkerWithoutALanguageIsUnchanged(t *testing.T) {
	if typedAtTerminal != "(typed at the terminal)" {
		t.Errorf("the fallback is %q", typedAtTerminal)
	}
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	f.showing(t)
	got := terminalAnswer(t, f, id, typedAtTerminal, "the answer")
	want := typedAtTerminal + "\nthe answer"
	if got.Message.Text != want {
		t.Errorf("posted %q, want %q", got.Message.Text, want)
	}
	if n := posts(f.driver, f.conv(id), want); n != 1 {
		t.Errorf("%d posts of %q, want one", n, want)
	}
	if len(got.Message.Notify) != 0 {
		t.Errorf("the answer pings %+v, want nobody", got.Message.Notify)
	}
}

// The marker is in the language of the event's scope: the catalog's Japanese
// where the scope is set to ja, the English where no language is set. The
// answer below it and the message's Notify are the same in both (#3005).
func TestTypedAtTerminalMarkerFollowsTheScopeLanguage(t *testing.T) {
	// activityFront shows two scopes: channel in Japanese, c2 with no
	// language, each its own threads.
	f := activityFront(t)
	var notifies [][]string
	for _, c := range []struct{ channel, marker string }{
		{channel, typedAtTerminalJA},
		{"c2", typedAtTerminal},
	} {
		id := f.startedIn(t, surface.Conversation{Channel: c.channel})
		got := terminalAnswer(t, f, id, c.marker, "the answer")
		if want := c.marker + "\nthe answer"; got.Message.Text != want {
			t.Errorf("%s: posted %q, want %q", c.channel, got.Message.Text, want)
		}
		if n := posts(f.driver, f.conv(id), c.marker); n != 0 {
			t.Errorf("%s: the marker alone was posted %d times", c.channel, n)
		}
		notifies = append(notifies, got.Message.Notify)
	}
	for _, n := range notifies {
		if !slices.Equal(n, notifies[0]) {
			t.Errorf("Notify %+v differs from %+v", n, notifies[0])
		}
	}
}
