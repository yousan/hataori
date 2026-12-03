package chat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/workspace"
)

func callRepo(t *testing.T, marker string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--initial-branch=main"}, {"add", "marker"}, {"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "fixture"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s: %v", b, err)
		}
	}
	return "file://" + filepath.ToSlash(dir)
}

type callWorkspaces struct {
	workspaces
	maker workspace.Maker
}

func (w callWorkspaces) Make(ctx context.Context, id control.ThreadID, repo string, placed func(core.Placement) error) (string, error) {
	return w.maker.Make(ctx, id, repo, placed)
}

// The driver is fake, the runner records fake agent launches, and workspace
// creation really clones two isolated fixture repositories. No agent CLI or
// terminal holder runs here.
func TestChannelWorkerCalls(t *testing.T) {
	repo, other := callRepo(t, "scope"), callRepo(t, "override")
	for _, tc := range []struct{ name, calls, repo, text, wantRepo, wantAgent, wantModel, wantEffort string }{
		{name: "explicit worker", calls: "worker", repo: repo, text: "do the work", wantRepo: repo, wantAgent: "scope-agent"},
		{name: "repo implies worker", repo: repo, text: "do the work", wantRepo: repo, wantAgent: "scope-agent"},
		{name: "repository override", calls: "worker", repo: repo, text: "repo:" + other + " do the work", wantRepo: other, wantAgent: "scope-agent"},
		{name: "selection options", calls: "worker", repo: repo, text: "agent:other model:model effort:high do the work", wantRepo: repo, wantAgent: "other", wantModel: "model", wantEffort: "high"},
		{name: "explicit repo without default", calls: "worker", text: "repo:" + other + " do the work", wantRepo: other, wantAgent: "scope-agent"},
		{name: "explicit conversation", calls: "conversation", repo: repo, text: "do the work"},
		{name: "legacy conversation", text: "do the work"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := conversationsFront(t)
			f.core.Workspaces = callWorkspaces{maker: workspace.Maker{Root: t.TempDir()}}
			f.fe.Scopes[channel] = Scope{Enabled: true, Conversations: true, Calls: tc.calls, Repo: tc.repo}
			sc := f.core.Scopes[channel]
			sc.Agent = "scope-agent"
			f.core.Scopes[channel] = sc
			f.core.Agents = map[string]core.AgentDefaults{"agent": {}, "scope-agent": {}, "other": {}}
			in := callMessage(chanConv, "call", fake.Person(owner), tc.text)
			for i := 0; i < 2; i++ {
				if err := f.fe.handle(in); err != nil {
					t.Fatal(err)
				}
			}
			launches := f.runner.all()
			if len(launches) != 1 {
				t.Fatalf("launches: %+v; logs: %v", launches, f.log.lines())
			}
			l := launches[0]
			info, err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}).Thread(context.Background(), l.Thread, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantRepo == "" {
				if info.Kind != control.KindConversation || !l.Confined || l.Input.Text != tc.text {
					t.Fatalf("conversation: %+v, %+v", info, l)
				}
				return
			}
			if l.Confined || info.Kind != control.KindOrdinary || info.Repo != tc.wantRepo || l.Input.Text != "do the work" || l.Agent != tc.wantAgent || l.Model != tc.wantModel || l.Effort != tc.wantEffort {
				t.Fatalf("worker: %+v, %+v", info, l)
			}
			opened := f.threads()
			if len(opened) != 1 || opened[0].From != in.Ref.ID {
				t.Fatalf("thread must open on the call: %+v", opened)
			}
			b, err := os.ReadFile(filepath.Join(l.Dir, "marker"))
			if err != nil {
				t.Fatal(err)
			}
			want := "scope"
			if tc.wantRepo == other {
				want = "override"
			}
			if string(b) != want {
				t.Fatalf("cloned %q, want %q", b, want)
			}
			// A redelivery after changing defaults and text keeps the accepted order.
			f.fe.Scopes[channel] = Scope{Enabled: true, Conversations: true, Calls: "conversation", Repo: other}
			in.Text = "<@self> changed"
			if err := f.fe.handle(in); err != nil {
				t.Fatal(err)
			}
			if len(f.runner.all()) != 1 {
				t.Fatal("redelivery started another session")
			}
			if err := f.core.Machine.Apply(context.Background(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
				t.Fatal(err)
			}
			next := callMessage(opened[0].Opened, "follow-up", fake.Person(owner), "continue here")
			if err := f.fe.handle(next); err != nil {
				t.Fatal(err)
			}
			got := f.runner.handed()
			if len(got) != 1 || !strings.Contains(got[0], "continue here") {
				t.Fatalf("worker input: %v", got)
			}
		})
	}
}

func TestWorkerCallLeavesExistingThreadConversationsAndGuestsUnchanged(t *testing.T) {
	for _, calls := range []string{"worker", "conversation"} {
		t.Run(calls, func(t *testing.T) {
			f := conversationsFront(t)
			f.fe.Scopes[channel] = Scope{Enabled: true, Conversations: true, Calls: calls, Repo: "https://example.com/r.git"}
			if err := f.fe.handle(callMessage(chanConv, "guest", fake.Person("guest"), "do the work")); err != nil {
				t.Fatal(err)
			}
			if len(f.runner.all()) != 0 || len(f.threads()) != 0 || len(f.log.lines()) != 1 || !strings.Contains(f.log.lines()[0], "control call refused") {
				t.Fatalf("guest: %v", f.log.lines())
			}
			conv := surface.Conversation{Channel: channel, Thread: "existing"}
			if err := f.fe.handle(callMessage(conv, "call", fake.Person(owner), "hello")); err != nil {
				t.Fatal(err)
			}
			l := f.runner.all()
			if len(l) != 1 || !l[0].Confined {
				t.Fatalf("existing thread: %+v", l)
			}
			if err := f.core.Machine.Apply(context.Background(), l[0].Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
				t.Fatal(err)
			}
			if err := f.fe.handle(callMessage(conv, "next", fake.Person(owner), "next")); err != nil {
				t.Fatal(err)
			}
			if got := f.runner.handed(); len(got) != 1 || got[0] != "deliver next" {
				t.Fatalf("conversation input: %v", got)
			}
		})
	}
}

func TestWorkerCallsDoNotRequireSupervisor(t *testing.T) {
	f := newFront(t, workspaces{})
	f.fe.Scopes[channel] = Scope{Enabled: true, Calls: "worker", Repo: "https://example.com/r.git"}
	if err := f.fe.handle(callMessage(chanConv, "call", fake.Person(owner), "work")); err != nil {
		t.Fatal(err)
	}
	if got := f.runner.all(); len(got) != 1 || got[0].Confined {
		t.Fatalf("worker: %+v", got)
	}
}
