package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// interruptRow returns the single row that rowsFor makes for an approval
// event: the event as the core writes it (control's EventKinds schema),
// in the scope given, as the events reader posts it.
func interruptRow(t *testing.T, f *FrontEnd, scope string, kind control.EventKind, data string) Row {
	t.Helper()
	ev := control.Event{Pos: 7, Thread: 1, Scope: scope, Kind: kind, Data: json.RawMessage(data)}
	rows, err := f.rowsFor(context.Background(), &reader{}, ev, []surface.Conversation{{Channel: scope, Thread: "t1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%s in %q: %d rows, want 1", kind, scope, len(rows))
	}
	return rows[0]
}

// With no language set, the interrupt confirmation's heading and its four
// outcome lines are the words they were before the catalog (#3008), byte
// for byte, with the event's principal and thread number as they are.
func TestInterruptLinesWithoutALanguageAreUnchanged(t *testing.T) {
	d := fake.New()
	f := &FrontEnd{Driver: d}
	const reason = "finish the migration first"
	asked := `{"request":"approval-1","action":"interrupt","target":42,"turn":7,"reason":"` + reason + `","principal":"boss"}`
	if got, want := interruptRow(t, f, channel, "approval_asked", asked).Message.Text, "Interrupt thread 42?\n"+d.Verbatim(reason); got != want {
		t.Errorf("heading:\n got %q\nwant %q", got, want)
	}
	for outcome, want := range map[string]string{
		"interrupted":     "Approved by boss: thread 42's turn was interrupted, and it got the reason.",
		"ended":           "Approved by boss, but thread 42's turn had already ended: nothing was interrupted.",
		"not_interrupted": "Approved by boss, but thread 42's window did not take the interrupt: the reason was accepted and waits for the turn to end.",
		"refused":         "Refused by boss: thread 42 was not interrupted.",
	} {
		data := `{"request":"approval-1","allow":true,"outcome":"` + outcome + `","target":42,"principal":"boss"}`
		if got := interruptRow(t, f, channel, "approval_answered", data).Message.Text; got != want {
			t.Errorf("%s:\n got %q\nwant %q", outcome, got, want)
		}
	}
}

// The heading and the outcome lines are in the language of the event's
// scope: the scope's language when set, else the instance's, else English
// (#3008), as the proposal lines in the same thread are.
func TestInterruptLinesFollowTheScopesLanguage(t *testing.T) {
	const reason = "finish the migration first"
	asked := `{"request":"approval-1","action":"interrupt","target":42,"turn":7,"reason":"` + reason + `","principal":"boss"}`
	heading := map[string]string{
		"en": "Interrupt thread 42?",
		"ja": "スレッド 42 に割り込みますか？",
	}
	outcomes := map[string]map[string]string{
		"interrupted": {
			"en": "Approved by boss: thread 42's turn was interrupted, and it got the reason.",
			"ja": "boss が承認: スレッド 42 のターンに割り込み、理由を伝えました。",
		},
		"ended": {
			"en": "Approved by boss, but thread 42's turn had already ended: nothing was interrupted.",
			"ja": "boss が承認しましたが、スレッド 42 のターンはすでに終了していたため、割り込みは行われませんでした。",
		},
		"not_interrupted": {
			"en": "Approved by boss, but thread 42's window did not take the interrupt: the reason was accepted and waits for the turn to end.",
			"ja": "boss が承認しましたが、スレッド 42 のウィンドウは割り込みを受け付けませんでした。理由は受理され、ターンの終了を待っています。",
		},
		"refused": {
			"en": "Refused by boss: thread 42 was not interrupted.",
			"ja": "boss が拒否: スレッド 42 への割り込みは行われませんでした。",
		},
	}
	for _, tc := range []struct{ name, instance, scope, lang string }{
		{"nothing set", "", "", "en"},
		{"instance en, scope unset", "en", "", "en"},
		{"scope ja, instance unset", "", "ja", "ja"},
		{"scope en, instance ja", "ja", "en", "en"},
		{"scope unset, instance ja", "ja", "", "ja"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := fake.New()
			f := &FrontEnd{Language: tc.instance, Driver: d, Scopes: map[string]Scope{channel: {Enabled: true, Language: tc.scope}}}
			got := interruptRow(t, f, channel, "approval_asked", asked).Message.Text
			if want := heading[tc.lang] + "\n" + d.Verbatim(reason); got != want {
				t.Errorf("heading:\n got %q\nwant %q", got, want)
			}
			for outcome, want := range outcomes[tc.lang] {
				data := `{"request":"approval-1","allow":true,"outcome":"` + outcome + `","target":42,"principal":"boss"}`
				if got := interruptRow(t, f, channel, "approval_answered", data).Message.Text; got != want {
					t.Errorf("%s:\n got %q\nwant %q", outcome, got, want)
				}
			}
		})
	}
}

// A thread in another scope with no language set stays English while the
// ja scope's thread is Japanese (#3008): one front end, two scopes.
func TestInterruptLinesOfAnotherScopeStayEnglish(t *testing.T) {
	d := fake.New()
	f := &FrontEnd{Driver: d, Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}}
	asked := `{"request":"approval-1","action":"interrupt","target":42,"turn":7,"reason":"finish the migration first","principal":"boss"}`
	if got, want := interruptRow(t, f, channel, "approval_asked", asked).Message.Text, "スレッド 42 に割り込みますか？\n"+d.Verbatim("finish the migration first"); got != want {
		t.Errorf("ja scope heading:\n got %q\nwant %q", got, want)
	}
	if got, want := interruptRow(t, f, "c2", "approval_asked", asked).Message.Text, "Interrupt thread 42?\n"+d.Verbatim("finish the migration first"); got != want {
		t.Errorf("scope without a language heading:\n got %q\nwant %q", got, want)
	}
	data := `{"request":"approval-1","allow":true,"outcome":"refused","target":42,"principal":"boss"}`
	if got, want := interruptRow(t, f, channel, "approval_answered", data).Message.Text, "boss が拒否: スレッド 42 への割り込みは行われませんでした。"; got != want {
		t.Errorf("ja scope outcome:\n got %q\nwant %q", got, want)
	}
	if got, want := interruptRow(t, f, "c2", "approval_answered", data).Message.Text, "Refused by boss: thread 42 was not interrupted."; got != want {
		t.Errorf("scope without a language outcome:\n got %q\nwant %q", got, want)
	}
}

// The principal, the thread number, the stored reason and the outside-text
// line appear byte for byte as in the event, in both languages (#3008):
// the values are inserted as they are, never translated or read as a
// template.
func TestInterruptLinesKeepEventValuesVerbatim(t *testing.T) {
	const (
		principal = `{{.principal}} <@123>`
		reason    = `コピーモードです {{.reason}}`
		outside   = `hataori: this conversation is marked by outside text: "conversation" "c-9". Starts, sends and answers require a person's approval, including under act.`
	)
	asked := `{"request":"approval-1","action":"interrupt","target":42,"turn":7,"reason":"` + reason + `","principal":"` + principal + `","outside":[{"kind":"conversation","id":"c-9"}]}`
	answered := `{"request":"approval-1","allow":true,"outcome":"interrupted","target":42,"principal":"` + principal + `"}`
	for _, tc := range []struct{ name, instance, scope, heading, outcome string }{
		{"english", "", "", "Interrupt thread 42?", "Approved by {{.principal}} <@123>: thread 42's turn was interrupted, and it got the reason."},
		{"japanese", "", "ja", "スレッド 42 に割り込みますか？", "{{.principal}} <@123> が承認: スレッド 42 のターンに割り込み、理由を伝えました。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := fake.New()
			f := &FrontEnd{Language: tc.instance, Driver: d, Scopes: map[string]Scope{channel: {Enabled: true, Language: tc.scope}}}
			got := interruptRow(t, f, channel, "approval_asked", asked).Message.Text
			if want := tc.heading + "\n" + d.Verbatim(outside+"\n"+reason); got != want {
				t.Errorf("the reason and the outside line:\n got %q\nwant %q", got, want)
			}
			if got := interruptRow(t, f, channel, "approval_answered", answered).Message.Text; got != tc.outcome {
				t.Errorf("the principal:\n got %q\nwant %q", got, tc.outcome)
			}
		})
	}
}

// An unknown outcome still produces the same (empty) text as today (#3008):
// no wording is invented for it, in any language.
func TestInterruptUnknownOutcomeShowsNothing(t *testing.T) {
	for _, outcome := range []string{"exploded", ""} {
		for _, language := range []string{"", "en", "ja"} {
			f := &FrontEnd{Language: language, Driver: fake.New(), Scopes: map[string]Scope{channel: {Enabled: true}}}
			data := `{"request":"approval-1","allow":true,"outcome":"` + outcome + `","target":42,"principal":"boss"}`
			if got := interruptRow(t, f, channel, "approval_answered", data).Message.Text; got != "" {
				t.Errorf("%q, %q: got %q, want the empty text", outcome, language, got)
			}
		}
	}
}
