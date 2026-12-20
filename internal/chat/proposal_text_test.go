package chat

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// Proposal headings and targets with no language set anywhere are the
// words they were before the catalog (#3010), byte for byte: the
// catalog's English rendered, not a fallback. The repository, numbers,
// setting values, the outside-text line and the final question mark
// appear as the event stored them.
func TestProposalHeadingWithoutALanguageIsUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, c := range []struct {
		name string
		data eventData
		want string
	}{
		{"start", eventData{Number: 3, Action: "start", Repo: "repo {{.machine}} <b>&</b>"},
			"start a thread in repo {{.machine}} <b>&</b>?"},
		{"start all settings", eventData{Number: 3, Action: "start", Repo: "r", Agent: "agent {{.agent}}", Model: "opus", Effort: "high", Machine: "mac-1"},
			"start a thread in r (agent agent {{.agent}}, model opus, effort high, machine mac-1)?"},
		{"research", eventData{Number: 4, Action: "start", Research: true, Repo: "r", Agent: "claude"},
			"start a read-only research thread, without the repository's settings, in r (agent claude)?"},
		{"send", eventData{Number: 5, Action: "send", Target: 42},
			"send to thread 42?"},
		{"send as answer", eventData{Number: 5, Action: "send", Target: 42, Question: "q1", Model: "opus"},
			"send to thread 42, as the answer to its open question (model opus)?"},
		{"deferred", eventData{Number: 6, Action: "send", Target: 42, Deferred: 9},
			"queue deferred instruction 9 for the same worker of thread 42?"},
		{"deferred as answer", eventData{Number: 6, Action: "send", Target: 42, Deferred: 9, Question: "q1"},
			"queue deferred instruction 9 for the same worker of thread 42, as the answer to its open question?"},
		{"outside", eventData{Number: 3, Action: "send", Target: 4, Outside: []control.OutsideText{{Kind: "message", ID: "source-message"}}},
			"hataori: this conversation is marked by outside text: \"message\" \"source-message\". Starts, sends and answers require a person's approval, including under act.\nsend to thread 4?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, scope := range []string{channel, "unknown"} {
				if got := f.proposalTextInScope(scope, c.data); got != c.want {
					t.Errorf("proposalTextInScope in %q: %q, want %q", scope, got, c.want)
				}
				if got, want := f.proposalHeading(scope, c.data), "Proposal "+strconv.FormatInt(c.data.Number, 10)+" of the supervisor:\n"+c.want; got != want {
					t.Errorf("proposalHeading in %q: %q, want %q", scope, got, want)
				}
			}
			if got := proposalText(c.data); got != c.want {
				t.Errorf("proposalText: %q, want %q", got, c.want)
			}
		})
	}
	// A broken language setting keeps the English words.
	broken := &FrontEnd{Language: "xx"}
	if got := broken.proposalHeading(channel, eventData{Number: 3, Action: "start", Repo: "r"}); got != "Proposal 3 of the supervisor:\nstart a thread in r?" {
		t.Errorf("proposalHeading with a broken language: %q", got)
	}
}

// The heading, target and setting words are in the language of the
// proposal's scope (#3010): Japanese in a scope set to ja, English in
// another scope of the same front end. Values and the outside-text line
// pass through byte for byte in both languages.
func TestProposalHeadingFollowsTheScope(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}}
	for _, c := range []struct {
		name string
		data eventData
		ja   string
	}{
		{"start all settings", eventData{Number: 3, Action: "start", Repo: "repo {{.repo}}", Agent: "claude {{.agent}}", Model: "opus", Effort: "high", Machine: "mac-1"},
			"スーパーバイザーの提案 3:\nrepo {{.repo}} でスレッドを開始する (エージェント claude {{.agent}}, モデル opus, 推論の強度 high, マシン mac-1)?"},
		{"research", eventData{Number: 4, Action: "start", Research: true, Repo: "r", Agent: "claude"},
			"スーパーバイザーの提案 4:\nr でリポジトリの設定を使わず、読み取り専用の調査スレッドを開始する (エージェント claude)?"},
		{"send", eventData{Number: 5, Action: "send", Target: 42},
			"スーパーバイザーの提案 5:\nスレッド 42 に送信する?"},
		{"send as answer", eventData{Number: 5, Action: "send", Target: 42, Question: "q1", Model: "opus"},
			"スーパーバイザーの提案 5:\nスレッド 42 に送信する（未回答の質問への回答として） (モデル opus)?"},
		{"deferred", eventData{Number: 6, Action: "send", Target: 42, Deferred: 9},
			"スーパーバイザーの提案 6:\nスレッド 42 の同じワーカー宛てに遅延指示 9 をキュー登録する?"},
		{"deferred as answer", eventData{Number: 6, Action: "send", Target: 42, Deferred: 9, Question: "q1"},
			"スーパーバイザーの提案 6:\nスレッド 42 の同じワーカー宛てに遅延指示 9 をキュー登録する（未回答の質問への回答として）?"},
		{"outside", eventData{Number: 3, Action: "send", Target: 4, Outside: []control.OutsideText{{Kind: "message", ID: "source-message"}}},
			"スーパーバイザーの提案 3:\nhataori: this conversation is marked by outside text: \"message\" \"source-message\". Starts, sends and answers require a person's approval, including under act.\nスレッド 4 に送信する?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := f.proposalHeading(channel, c.data); got != c.ja {
				t.Errorf("proposalHeading in ja scope: %q, want %q", got, c.ja)
			}
			if got, want := f.proposalHeading("c2", c.data), "Proposal "+strconv.FormatInt(c.data.Number, 10)+" of the supervisor:\n"+proposalText(c.data); got != want {
				t.Errorf("proposalHeading in untranslated scope: %q, want %q", got, want)
			}
		})
	}
}

// A proposal_made event is posted with its heading, target and settings
// in its thread's scope language, and the stored proposal text verbatim
// (#3010).
func TestProposalMadeFollowsTheThreadsScope(t *testing.T) {
	f := activityFront(t)
	for _, c := range []struct {
		channel string
		data    map[string]any
		want    string
	}{
		{channel,
			map[string]any{"request": "req1", "number": 7, "action": "start", "repo": "repo-ja", "agent": "claude", "model": "opus", "text": "stored {{.text}} text"},
			"スーパーバイザーの提案 7:\n[verbatim]\nrepo-ja でスレッドを開始する (エージェント claude, モデル opus)?\n[end of verbatim]\n[verbatim]\nstored {{.text}} text\n[end of verbatim]"},
		{"c2",
			map[string]any{"request": "req2", "number": 8, "action": "send", "target": 42, "question": "q1", "text": "stored send"},
			"Proposal 8 of the supervisor:\n[verbatim]\nsend to thread 42, as the answer to its open question?\n[end of verbatim]\n[verbatim]\nstored send\n[end of verbatim]"},
	} {
		id := f.startedIn(t, surface.Conversation{Channel: c.channel})
		// f.event adds a session field, which proposal_made does not take.
		b, _ := json.Marshal(c.data)
		err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
			_, err := tx.Append(context.Background(), control.Event{Thread: id, Kind: "proposal_made", Data: b})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		f.postedUntil(t, id, c.want)
	}
}
