package chat

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

const (
	activityAttachmentFailed   = "Detailed activity could not be attached."
	activityConsolidated       = "Final consolidated activity (bounded full turn)."
	activityAttachmentFailedJa = "詳細なアクティビティを添付できませんでした。"
	activityConsolidatedJa     = "最終的なアクティビティのまとめ（上限内のターン全体）。"
)

// With no language set anywhere, the detailed-activity notices are the
// words they were before the catalog (#2001), byte for byte: the catalog's
// English, not a fallback.
func TestActivityNoticesWithoutALanguageAreUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, c := range []struct{ id, want string }{
		{"activity.attachment_failed", activityAttachmentFailed},
		{"activity.consolidated", activityConsolidated},
	} {
		for _, scope := range []string{channel, "unknown"} {
			if got := f.activityLine(scope, c.id, "not rendered"); got != c.want {
				t.Errorf("%s in %q: %q, want %q", c.id, scope, got, c.want)
			}
		}
	}
}

// activityFront has two scopes, channel in Japanese and "c2" with no
// language, and shows events.
func activityFront(t *testing.T, opts ...func(*FrontEnd)) *front {
	t.Helper()
	f := newFront(t, workspaces{}, append([]func(*FrontEnd){func(fe *FrontEnd) {
		fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}
	}}, opts...)...)
	f.core.Scopes["c2"] = core.Scope{Enabled: true, Owner: "chat"}
	f.showing(t)
	return f
}

// startedIn starts a thread in the channel of conv and returns it.
func (f *front) startedIn(t *testing.T, conv surface.Conversation) control.ThreadID {
	t.Helper()
	before := 0
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpOpenThread {
			before++
		}
	}
	f.deliver(conv, fake.Person(owner), "!go repo:https://example.com/r.git the prompt")
	var th surface.Conversation
	waitFor(t, "the thread", func() bool {
		n := 0
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpOpenThread {
				if n == before {
					th = c.Opened
					return true
				}
				n++
			}
		}
		return false
	})
	api := f.fe.API(control.Caller{Principal: "owner", Scopes: []string{conv.Channel}, May: control.OpRead})
	ti, ok, err := f.fe.threadIn(context.Background(), api, th)
	if err != nil || !ok {
		t.Fatalf("no thread in %+v: %v", th, err)
	}
	return ti.ID
}

// activityTurn runs turn 8 of thread id with tool activity, and waits for
// the marker posted after its end.
func activityTurn(f *front, t *testing.T, id control.ThreadID, marker string) {
	t.Helper()
	f.at(t, id, 0, "turn_started", map[string]any{"turn": 8, "by": "agent"})
	for _, tool := range []string{"one", "two", "three"} {
		f.at(t, id, 1, "tool_started", map[string]any{"id": tool, "tool": "shell", "activity": "command: echo " + strings.Repeat("日本語 "+tool+" ", 12)})
		f.at(t, id, 2, "tool_ended", map[string]any{"id": tool, "tool": "shell", "activity": "result: " + strings.Repeat(tool+" done ", 10)})
	}
	f.at(t, id, 3, "text", map[string]any{"text": "ordinary final answer", "final": true})
	f.at(t, id, 3, "turn_ended", map[string]any{"turn": 8, "outcome": "completion", "by": "agent", "background": 0})
	f.at(t, id, 3, "text", map[string]any{"text": marker, "final": false})
	f.postedUntil(t, id, marker)
}

// A turn of a scope whose language is ja gets the detailed-activity
// notices in Japanese; a turn of a scope with no language gets them in
// English (#2001).
func TestActivityNoticesFollowTheTurnsScope(t *testing.T) {
	t.Run("attachment failed", func(t *testing.T) {
		f := activityFront(t, func(fe *FrontEnd) {
			fe.FileDir = filepath.Join(t.TempDir(), "not-directory")
			if err := os.WriteFile(fe.FileDir, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		})
		for _, c := range []struct{ channel, want, other string }{
			{channel, activityAttachmentFailedJa, activityAttachmentFailed},
			{"c2", activityAttachmentFailed, activityAttachmentFailedJa},
		} {
			id := f.startedIn(t, surface.Conversation{Channel: c.channel})
			activityTurn(f, t, id, "marker "+c.channel)
			if n := posts(f.driver, f.conv(id), c.want); n != 1 {
				t.Errorf("%s: %q posted %d times, want once", c.channel, c.want, n)
			}
			if n := posts(f.driver, f.conv(id), c.other); n != 0 {
				t.Errorf("%s: %q posted %d times", c.channel, c.other, n)
			}
		}
	})
	t.Run("consolidated", func(t *testing.T) {
		c0 := &clock{t: t0}
		f := activityFront(t, withClock(c0), func(fe *FrontEnd) {
			fe.FileDir = t.TempDir()
			fe.ProgressLogModes = map[string]activity.Mode{channel: activity.Streaming, "c2": activity.Streaming}
		})
		for _, c := range []struct{ channel, want, other string }{
			{channel, activityConsolidatedJa, activityConsolidated},
			{"c2", activityConsolidated, activityConsolidatedJa},
		} {
			id := f.startedIn(t, surface.Conversation{Channel: c.channel})
			activityTurn(f, t, id, "marker "+c.channel)
			if n := posts(f.driver, f.conv(id), c.want); n != 1 {
				t.Errorf("%s: %q posted %d times, want once", c.channel, c.want, n)
			}
			if n := posts(f.driver, f.conv(id), c.other); n != 0 {
				t.Errorf("%s: %q posted %d times", c.channel, c.other, n)
			}
		}
	})
}

// attachedMessage is a post that carries files: its text, and each file's
// name and contents.
type attachedMessage struct {
	Text  string
	Files [][2]string
}

func attachedMessages(t *testing.T, f *front, id control.ThreadID) []attachedMessage {
	t.Helper()
	var out []attachedMessage
	for _, c := range f.driver.Calls(f.conv(id)) {
		if c.Op != fake.OpPost || len(c.Message.Files) == 0 {
			continue
		}
		m := attachedMessage{Text: c.Message.Text}
		for _, file := range c.Message.Files {
			data, err := os.ReadFile(file.Path)
			if err != nil {
				t.Fatal(err)
			}
			m.Files = append(m.Files, [2]string{file.Name, string(data)})
		}
		out = append(out, m)
	}
	return out
}

// The language changes only the label: the attached files, their names,
// their contents and how they are split into messages are the same in
// English and in Japanese, and outside streaming mode the files carry no
// label in either (#2001).
func TestActivityAttachmentsAreTheSameInEveryLanguage(t *testing.T) {
	for _, mode := range []activity.Mode{activity.Streaming, activity.FinalOnly} {
		t.Run(string(mode), func(t *testing.T) {
			got := map[string][]attachedMessage{}
			for _, language := range []string{"", "ja"} {
				c0 := &clock{t: t0}
				f := newFront(t, workspaces{}, withClock(c0), func(fe *FrontEnd) {
					fe.FileDir = t.TempDir()
					fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: language}}
					fe.ProgressLogModes = map[string]activity.Mode{channel: mode}
				})
				// Small files, two to a message: the turn's activity is split
				// into several files and several messages.
				f.driver.SetLimits(surface.Limits{MaxText: 2000, MaxChoices: 5, MaxFiles: 2, MaxFileBytes: 300})
				f.showing(t)
				id, _ := f.started(t)
				activityTurn(f, t, id, "marker")
				got[language] = attachedMessages(t, f, id)
			}
			en, ja := got[""], got["ja"]
			wantEn, wantJa := "", ""
			if mode == activity.Streaming {
				wantEn, wantJa = activityConsolidated, activityConsolidatedJa
			}
			labelled := 0
			for _, m := range en {
				if m.Text == wantEn && strings.HasPrefix(m.Files[0][0], "progress-0") {
					labelled++
				}
			}
			if labelled < 2 || len(en[0].Files) != 2 {
				t.Fatalf("the activity was not split into several messages of several files: %+v", en)
			}
			if len(ja) != len(en) {
				t.Fatalf("%d messages in Japanese, %d in English", len(ja), len(en))
			}
			for i := range en {
				if en[i].Text == wantEn && wantEn != "" {
					if ja[i].Text != wantJa {
						t.Errorf("message %d: label %q, want %q", i, ja[i].Text, wantJa)
					}
				} else if ja[i].Text != en[i].Text {
					t.Errorf("message %d: text %q, want %q", i, ja[i].Text, en[i].Text)
				}
				if mode != activity.Streaming && (en[i].Text != "" || ja[i].Text != "") {
					t.Errorf("message %d carries a label outside streaming mode: %q / %q", i, en[i].Text, ja[i].Text)
				}
				if !reflect.DeepEqual(ja[i].Files, en[i].Files) {
					t.Errorf("message %d: files differ:\n%q\n%q", i, ja[i].Files, en[i].Files)
				}
			}
		})
	}
}
