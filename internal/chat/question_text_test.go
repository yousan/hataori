package chat

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface/fake"
)

// With no language set anywhere, the lines under an answered and a
// withdrawn question are the words they were before the catalog (#2000),
// byte for byte: the catalog's English, not a fallback. The answer is
// inserted as it is, never read as a template.
func TestQuestionEndLinesWithoutALanguageAreUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, scope := range []string{channel, "unknown"} {
		if got := f.questionEnd(scope, false, ""); got != "(No longer waiting for an answer.)" {
			t.Errorf("withdrawn in %q: %q", scope, got)
		}
		for _, answer := range []string{"blue", "{{.answer}} and {{.x}}", ""} {
			if got, want := f.questionEnd(scope, true, answer), "Answered: "+answer; got != want {
				t.Errorf("answered in %q: %q, want %q", scope, got, want)
			}
		}
	}
	// A broken language setting keeps the English words.
	broken := &FrontEnd{Language: "xx"}
	if got := broken.questionEnd(channel, true, "blue"); got != "Answered: blue" {
		t.Errorf("answered with a broken language: %q", got)
	}
}

// The lines are in the language of the question's scope: Japanese in a
// scope set to ja, English in another scope of the same front end.
func TestQuestionEndLinesFollowTheScope(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}}
	for _, c := range []struct{ scope, withdrawn, answered string }{
		{channel, "（回答待ちは終了しました。）", "回答済み: {{.answer}} blue"},
		{"c2", "(No longer waiting for an answer.)", "Answered: {{.answer}} blue"},
	} {
		if got := f.questionEnd(c.scope, false, ""); got != c.withdrawn {
			t.Errorf("withdrawn in %s: %q, want %q", c.scope, got, c.withdrawn)
		}
		if got := f.questionEnd(c.scope, true, "{{.answer}} blue"); got != c.answered {
			t.Errorf("answered in %s: %q, want %q", c.scope, got, c.answered)
		}
	}
}

// A question shown with choices loses them once answered or withdrawn,
// and the line under it is in the scope's language: the answer as the
// person gave it, only trimmed, and the line cut to endMax (#2000).
func TestQuestionEndEditsInTheScopesLanguage(t *testing.T) {
	answer := "{{.answer}} " + strings.Repeat("blue ", 60)
	for _, c := range []struct{ language, answered, withdrawn string }{
		{"", "Answered: ", "(No longer waiting for an answer.)"},
		{"ja", "回答済み: ", "（回答待ちは終了しました。）"},
	} {
		t.Run("language="+c.language, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: c.language}}
			})
			id, trigger := f.started(t)
			f.showing(t)
			turn(f, t, id, 1, trigger.Ref.ID)
			f.event(t, id, "request", map[string]any{"request": "1:q1", "approval": false, "text": "Which colour?", "choices": []string{"red", "blue"}})
			f.event(t, id, "answer", map[string]any{"turn": 2, "text": "  " + answer + "\n", "request": "1:q1"})
			f.event(t, id, "request", map[string]any{"request": "2:q2", "approval": false, "text": "Which size?", "choices": []string{"S", "M"}})
			f.event(t, id, "request_withdrawn", map[string]any{"request": "2:q2"})
			f.event(t, id, "text", map[string]any{"text": "after", "final": false})
			f.postedUntil(t, id, "after")
			var edits []string
			for _, call := range f.driver.Calls(f.threads()[0].Opened) {
				if call.Op == fake.OpEdit {
					if len(call.Message.Choices) != 0 {
						t.Errorf("edit %q keeps choices %v", call.Message.Text, call.Message.Choices)
					}
					edits = append(edits, call.Message.Text)
				}
			}
			end := cut(c.answered+strings.TrimSpace(answer), endMax)
			want := []string{"Which colour?\n\n" + end, "Which size?\n\n" + c.withdrawn}
			if len(edits) != len(want) {
				t.Fatalf("edits %q, want %q", edits, want)
			}
			for i := range want {
				if edits[i] != want[i] {
					t.Errorf("edit %d: %q, want %q", i, edits[i], want[i])
				}
			}
			if n := len([]rune(end)); n != endMax || !strings.HasPrefix(end, c.answered+"{{.answer}} blue blue") || !strings.HasSuffix(end, "…") {
				t.Errorf("end line %q (%d characters), want the verbatim answer cut to %d", end, n, endMax)
			}
		})
	}
}
