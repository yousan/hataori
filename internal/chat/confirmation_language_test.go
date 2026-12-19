package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// With no language set anywhere, a confirmation's labels are Approve and
// Refuse and its no-buttons line is byte for byte the words the chat showed
// before the catalog (#3009), and the choice tokens are the request and the
// option's index: ask:<request>#0 and ask:<request>#1.
func TestConfirmationWordsWithoutALanguageAreUnchanged(t *testing.T) {
	d := fake.New()
	f := &FrontEnd{Driver: d, Scopes: map[string]Scope{channel: {Enabled: true}}}
	m := f.confirmationMessage(channel, "approval-1", "Interrupt thread 42?", "the reason")
	if want := "Interrupt thread 42?\n[verbatim]\nthe reason\n[end of verbatim]"; m.Text != want {
		t.Errorf("text %q, want %q", m.Text, want)
	}
	want := []surface.Choice{
		{Label: "Approve", Token: "ask:approval-1#0"},
		{Label: "Refuse", Token: "ask:approval-1#1"},
	}
	if len(m.Choices) != 2 || m.Choices[0] != want[0] || m.Choices[1] != want[1] {
		t.Fatalf("choices %+v, want %v", m.Choices, want)
	}
	// Where the chat service shows no buttons, the line is the English one.
	l := d.Limits()
	l.MaxChoices = 1
	d.SetLimits(l)
	m = f.confirmationMessage(channel, "approval-1", "Interrupt thread 42?", "the reason")
	if want := "Interrupt thread 42?\n[verbatim]\nthe reason\n[end of verbatim]\nThis chat service shows no buttons, so this cannot be approved here."; m.Text != want {
		t.Errorf("no-button text %q, want %q", m.Text, want)
	}
	if len(m.Choices) != 0 {
		t.Errorf("choices %+v, want none", m.Choices)
	}
	// A broken language setting keeps the English words.
	broken := &FrontEnd{Driver: fake.New(), Language: "xx", Scopes: map[string]Scope{channel: {Enabled: true}}}
	m = broken.confirmationMessage(channel, "approval-1", "Interrupt thread 42?", "the reason")
	if len(m.Choices) != 2 || m.Choices[0].Label != "Approve" || m.Choices[1].Label != "Refuse" {
		t.Errorf("choices with a broken language: %+v", m.Choices)
	}
}

// A confirmation in a scope set to ja shows the catalog's Japanese labels and
// Japanese no-buttons line, while a confirmation in another scope of the same
// front end, with no language set, stays English (#3009).
func TestConfirmationWordsFollowTheScope(t *testing.T) {
	d := fake.New()
	f := &FrontEnd{Driver: d, Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}}
	for _, c := range []struct {
		scope, approve, refuse, line string
	}{
		{channel, "承認", "拒否", "\nこのチャットサービスにはボタンが表示されないため、ここでは承認できません。"},
		{"c2", "Approve", "Refuse", "\nThis chat service shows no buttons, so this cannot be approved here."},
	} {
		m := f.confirmationMessage(c.scope, "approval-1", "Interrupt thread 42?", "the reason")
		if len(m.Choices) != 2 || m.Choices[0].Label != c.approve || m.Choices[1].Label != c.refuse {
			t.Errorf("%s: choices %+v, want %q and %q", c.scope, m.Choices, c.approve, c.refuse)
		}
		// The tokens are the same in every language.
		for i, tok := range []string{"ask:approval-1#0", "ask:approval-1#1"} {
			if m.Choices[i].Token != tok {
				t.Errorf("%s: choice %d token %q, want %q", c.scope, i, m.Choices[i].Token, tok)
			}
		}
		l := d.Limits()
		l.MaxChoices = 1
		d.SetLimits(l)
		m = f.confirmationMessage(c.scope, "approval-1", "Interrupt thread 42?", "the reason")
		if want := "Interrupt thread 42?\n[verbatim]\nthe reason\n[end of verbatim]" + c.line; m.Text != want {
			t.Errorf("%s: no-button text %q, want %q", c.scope, m.Text, want)
		}
		l.MaxChoices = 5
		d.SetLimits(l)
	}
}

// confirmationPress is one pressed button of a confirmation, as the core sees
// the answer: the approval's recorded outcome and who the core says answered.
type confirmationPress struct {
	outcome string
	asker   string
}

// pressRun records one pressed confirmation, for comparing the languages.
type pressRun struct {
	language       string
	option         int
	outcome, asker string
}

// Pressing a button shown in Japanese answers the request exactly as an
// English press does: the token carries the request and the option's index,
// never the label (#3009). Approve and refuse are each pressed in both
// languages, and what the core records is the same.
func TestAPressedConfirmationAnswersAsInEnglish(t *testing.T) {
	var results []pressRun
	for _, c := range []struct {
		name   string
		option int
	}{
		{"approve", 0},
		{"refuse", 1},
	} {
		for _, language := range []string{"", "ja"} {
			t.Run(fmt.Sprintf("%s/language=%q", c.name, language), func(t *testing.T) {
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: language}, "off": {}}
				})
				// The target's session is brought to a running turn, as the
				// agent would; the hook asks from the second thread.
				target := f.runningThread(t)
				asksIn := f.startedIn(t, chanConv)
				if len(f.threads()) != 2 {
					t.Fatalf("%d threads", len(f.threads()))
				}
				f.showing(t)
				asker := f.core.As(control.Caller{Principal: "hook", Scopes: []string{channel}, May: control.OpAsk, AsksIn: asksIn})
				handle, err := asker.AskInterrupt(context.Background(), target, "", "because the turn must stop")
				if err != nil {
					t.Fatal(err)
				}
				// The confirmation is shown in the scope's language, with the
				// tokens the language never changes.
				var msg fake.Call
				waitFor(t, "the confirmation", func() bool {
					for _, call := range f.driver.Calls(f.conv(asksIn)) {
						if call.Op == fake.OpPost && len(call.Message.Choices) == 2 {
							msg = call
							return true
						}
					}
					return false
				})
				approve, refuse := "Approve", "Refuse"
				if language == "ja" {
					approve, refuse = "承認", "拒否"
				}
				if msg.Message.Choices[0].Label != approve || msg.Message.Choices[1].Label != refuse {
					t.Fatalf("choices %+v, want %q and %q", msg.Message.Choices, approve, refuse)
				}
				for i, tok := range []string{fmt.Sprintf("ask:%s#0", handle), fmt.Sprintf("ask:%s#1", handle)} {
					if msg.Message.Choices[i].Token != tok {
						t.Errorf("choice %d token %q, want %q", i, msg.Message.Choices[i].Token, tok)
					}
				}
				// A supervisor's proposal is shown by the same presentation.
				// Appended directly: the f.event helper adds a session field
				// that this kind's schema does not have.
				data, _ := json.Marshal(map[string]any{"request": "proposal-1", "number": 7, "action": "start", "text": "the proposal's reason"})
				err = f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
					_, err := tx.Append(context.Background(), control.Event{Thread: asksIn, Kind: control.EventKind("proposal_made"), Data: data})
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				waitFor(t, "the proposal", func() bool {
					for _, call := range f.driver.Calls(f.conv(asksIn)) {
						if call.Op == fake.OpPost && strings.HasPrefix(call.Message.Text, "Proposal 7 of the supervisor:\n") && len(call.Message.Choices) == 2 {
							if call.Message.Choices[0].Label != approve || call.Message.Choices[1].Label != refuse {
								t.Errorf("proposal choices %+v, want %q and %q", call.Message.Choices, approve, refuse)
							}
							for i, tok := range []string{"ask:proposal-1#0", "ask:proposal-1#1"} {
								if call.Message.Choices[i].Token != tok {
									t.Errorf("proposal choice %d token %q, want %q", i, call.Message.Choices[i].Token, tok)
								}
							}
							return true
						}
					}
					return false
				})
				// The press: its token carries the request and the option's
				// index, and answers the request through the core.
				f.fe.Choice(surface.Selection{Ref: msg.Ref, Author: fake.Person(owner),
					Token: fmt.Sprintf("ask:%s#%d", handle, c.option)})
				var got confirmationPress
				waitFor(t, "the approval's answer", func() bool {
					got = confirmationPress{}
					var outcome, principal string
					err := f.fe.Outbox.Store.DB.QueryRow(`SELECT data->>'outcome', data->>'principal' FROM events WHERE thread_id = ? AND kind = 'approval_answered'`, int64(asksIn)).
						Scan(&outcome, &principal)
					if err != nil {
						return false
					}
					got.outcome, got.asker = outcome, principal
					return true
				})
				if got.asker != "owner" {
					t.Errorf("answered by %q, want the owner who pressed", got.asker)
				}
				if c.name == "refuse" && got.outcome != "refused" {
					t.Errorf("outcome %q, want refused", got.outcome)
				}
				if c.name == "approve" && got.outcome == "refused" {
					t.Errorf("approve recorded %q", got.outcome)
				}
				results = append(results, pressRun{language: language, option: c.option, asker: got.asker, outcome: got.outcome})
			})
		}
	}
	// What the core records of a press does not depend on the language: each
	// of the four runs above answers the same way as its English twin.
	byOption := map[int]map[string]string{} // option → language → outcome
	for _, r := range results {
		lang := r.language
		if lang == "" {
			lang = "en"
		}
		if byOption[r.option] == nil {
			byOption[r.option] = map[string]string{}
		}
		byOption[r.option][lang] = r.outcome
	}
	for option, got := range byOption {
		if len(got) != 2 || got["en"] != got["ja"] {
			t.Errorf("option %d: outcomes %v, want the same in both languages", option, got)
		}
	}
}
