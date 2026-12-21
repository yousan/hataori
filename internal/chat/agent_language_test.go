package chat

import (
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// notWorkerJapanese is the outside-worker refusal of /agent in ja.
const notWorkerJapanese = "ここはワーカースレッドではありません。/agent は hataori のワーカースレッドのエージェントを表示します。何も変更していません。"

// agentReplies has the owner use /agent in the worker thread, whose
// session is set to agent, model and effort, and in the channel, and
// returns the thread's number and the two answers.
func agentReplies(t *testing.T, f *front, agent, model, effort string) (control.ThreadID, string, string) {
	t.Helper()
	id, _ := f.started(t)
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE sessions SET agent = ?, model = ?, effort = ?`, agent, model, effort); err != nil {
		t.Fatal(err)
	}
	conv := f.conv(id)
	c := f.command(conv, fake.Person(owner), "s1", agentCommand)
	r := f.command(chanConv, fake.Person(owner), "r1", agentCommand)
	f.settled(t, conv, chanConv)
	status := answersTo(f.driver, conv, c)
	refusal := answersTo(f.driver, chanConv, r)
	if len(status) != 1 || len(refusal) != 1 {
		t.Fatalf("answered %q in the thread and %q in the channel, want one each", status, refusal)
	}
	return id, status[0], refusal[0]
}

// With no language set, /agent replies in English, including the unavailable list.
func TestAgentRepliesWithoutLanguageUseEnglish(t *testing.T) {
	for _, tc := range []struct {
		name, model, effort, want string
	}{
		{"set", "model-x", "high", "Agent: agent\nModel: model-x\nEffort: high"},
		{"defaults", "", "", "Agent: agent\nModel: the agent's default\nEffort: the agent's default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{})
			id, status, refusal := agentReplies(t, f, "agent", tc.model, tc.effort)
			if want := fmt.Sprintf("Thread #%d\n%s\n\n%s", id, tc.want, choicesUnavailableEnglish); status != want {
				t.Errorf("status %q, want %q", status, want)
			}
			if want := "This is no worker thread: /agent shows the agent of a hataori worker thread. Nothing was changed."; refusal != want {
				t.Errorf("refusal %q, want %q", refusal, want)
			}
		})
	}
}

// With ja on the channel's scope, both replies are Japanese, the default
// wording included; the agent, model and effort are inserted as they are,
// a template-like value too.
func TestAgentRepliesFollowTheScopesLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, agent, model, effort, want string
	}{
		{"set", "{{.x}}", `{{printf "%s" .model}}`, "{{.effort}}", "エージェント: {{.x}}\nモデル: {{printf \"%s\" .model}}\n推論の強度: {{.effort}}"},
		{"defaults", "agent", "", "", "エージェント: agent\nモデル: エージェントの既定値\n推論の強度: エージェントの既定値"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"}
			})
			id, status, got := agentReplies(t, f, tc.agent, tc.model, tc.effort)
			if want := fmt.Sprintf("スレッド #%d\n%s\n\n%s", id, tc.want, choicesUnavailableJapanese); status != want {
				t.Errorf("status %q, want %q", status, want)
			}
			if got != notWorkerJapanese {
				t.Errorf("refusal %q, want %q", got, notWorkerJapanese)
			}
		})
	}
}

// Each reply follows the channel it is posted in: with ja on the instance,
// a scope set to en stays English, and a scope with no language of its own
// gets the instance's ja.
func TestAgentRepliesFollowTheChannelNotTheInstance(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Language = "ja"
		fe.Scopes[channel] = Scope{Enabled: true, Language: "en"}
		fe.Scopes["c2"] = Scope{Enabled: true}
	})
	id, status, refusal := agentReplies(t, f, "agent", "", "")
	if want := fmt.Sprintf("Thread #%d\nAgent: agent\nModel: the agent's default\nEffort: the agent's default\n\n%s", id, choicesUnavailableEnglish); status != want {
		t.Errorf("status %q, want %q", status, want)
	}
	if refusal != notWorker {
		t.Errorf("refusal %q, want %q", refusal, notWorker)
	}
	other := surface.Conversation{Channel: "c2"}
	c := f.command(other, fake.Person(owner), "o1", agentCommand)
	waitFor(t, "the answer in c2", func() bool { return len(answersTo(f.driver, other, c)) > 0 })
	if got := answersTo(f.driver, other, c); len(got) != 1 || got[0] != notWorkerJapanese {
		t.Errorf("in a scope of no language: answered %q", got)
	}
}
