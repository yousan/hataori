package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/host"
)

// Seed the disposable workspace before the fake starts its held turn.
type pendingWorkDir struct {
	workDir
	seed func(string)
}

func (w pendingWorkDir) Make(ctx context.Context, th control.ThreadID, repo string, placed func(core.Placement) error) (string, error) {
	dir, err := w.workDir.Make(ctx, th, repo, placed)
	if err == nil {
		w.seed(dir)
	}
	return dir, err
}

// These are normalized facts from test-owned Git repositories, not an
// external-output parser. Disable optional index refreshes while observing.
func pendingWorkGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("workspace preservation: git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func pendingWorkWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedPendingWork(t *testing.T, dir string) {
	t.Helper()
	git := func(args ...string) string { return pendingWorkGit(t, dir, args...) }
	git("init", "-q", "-b", "published")
	pendingWorkWrite(t, dir, ".gitignore", "ignored-sentinel\n")
	pendingWorkWrite(t, dir, "tracked.txt", "published\n")
	git("add", ".gitignore", "tracked.txt")
	git("commit", "-qm", "Published baseline")
	remote := filepath.Join(t.TempDir(), "origin.git")
	git("init", "--bare", "-q", remote)
	git("remote", "add", "origin", remote)
	git("push", "-q", "origin", "published")
	git("switch", "-qc", "unpublished")
	pendingWorkWrite(t, dir, "committed.txt", "unpushed branch work\n")
	git("add", "committed.txt")
	git("commit", "-qm", "Unpublished branch work")
	if got := git("branch", "-r", "--contains", "HEAD"); strings.TrimSpace(got) != "" {
		t.Fatalf("fixture commit was already published: %q", got)
	}
	pendingWorkWrite(t, dir, "tracked.txt", "stashed work\n")
	git("stash", "push", "-qm", "Unpublished stash")
	pendingWorkWrite(t, dir, "tracked.txt", "staged work\x00\n")
	git("add", "tracked.txt")
	pendingWorkWrite(t, dir, "tracked.txt", "unstaged work\x00\n")
	pendingWorkWrite(t, dir, "ignored-sentinel", "ignored work\x00\n")
	pendingWorkWrite(t, dir, "untracked-sentinel", "untracked work\x00\n")
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	pendingWorkGit(t, nested, "init", "-q", "-b", "nested-unpublished")
	pendingWorkWrite(t, nested, "nested.txt", "nested unpublished commit\n")
	pendingWorkGit(t, nested, "add", "nested.txt")
	pendingWorkGit(t, nested, "commit", "-qm", "Nested unpublished work")
	pendingWorkWrite(t, nested, "nested.txt", "nested staged work\n")
	pendingWorkGit(t, nested, "add", "nested.txt")
	pendingWorkWrite(t, nested, "nested.txt", "nested dirty work\x00\n")
	pendingWorkWrite(t, nested, "untracked.txt", "nested untracked work\n")
}

// Keep separate names for refs, staged blobs, raw indexes and worktree bytes:
// status alone cannot prove any of these were preserved.
func pendingWorkFacts(t *testing.T, dir string) map[string]string {
	t.Helper()
	facts := map[string]string{}
	for _, repo := range []string{".", "nested"} {
		root := filepath.Join(dir, repo)
		for name, args := range map[string][]string{
			"refs":   {"for-each-ref", "--format=%(refname) %(objectname)"},
			"head":   {"symbolic-ref", "HEAD"},
			"status": {"status", "--porcelain=v1", "--untracked-files=all", "--ignored"},
			"index":  {"ls-files", "--stage"},
		} {
			facts[repo+"/"+name] = pendingWorkGit(t, root, args...)
		}
		b, err := os.ReadFile(filepath.Join(root, ".git", "index"))
		if err != nil {
			t.Fatalf("workspace preservation: %s/index bytes: %v", repo, err)
		}
		facts[repo+"/index bytes"] = string(b)
	}
	facts["stash contents"] = pendingWorkGit(t, dir, "show", "stash:tracked.txt")
	facts["staged contents"] = pendingWorkGit(t, dir, "show", ":tracked.txt")
	facts["nested staged contents"] = pendingWorkGit(t, filepath.Join(dir, "nested"), "show", ":nested.txt")
	for _, name := range []string{".gitignore", "notes.txt", "committed.txt", "tracked.txt", "ignored-sentinel", "untracked-sentinel", "nested/nested.txt", "nested/untracked.txt"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("workspace preservation: %s bytes: %v", name, err)
		}
		facts[name+" bytes"] = string(b)
	}
	return facts
}

func assertPendingWork(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	after := pendingWorkFacts(t, dir)
	for name, want := range before {
		if got := after[name]; got != want {
			t.Errorf("workspace preservation: %s changed: got %q, want %q", name, got, want)
		}
	}
}

func TestPendingAgentSwitchPreservesUnpublishedWorkspace(t *testing.T) {
	for _, restart := range []string{"before application", "after commit"} {
		t.Run(restart, func(t *testing.T) {
			ctx := context.Background()
			rec := &recorder{inputs: map[string][]string{}}
			o := options{conversations: t.TempDir(), inputTimeout: "15s", wrap: func(a agent.Adapter) agent.Adapter { rec.Adapter = a; return rec }}
			f := newFixture(t, o)
			defer func() {
				if t.Failed() {
					t.Log(f.log.String())
				}
			}()
			configure := func(c *core.Core, r *Runner) {
				c.SwitchCaller = func(_ context.Context, old control.Caller, scope, repo string) (control.Caller, error) {
					return control.Caller{From: old.From, Scopes: []string{scope}, May: all}, nil
				}
				c.Agents = map[string]core.AgentDefaults{"fake": {}, "other": {}}
				r.Adapters["other"] = r.Adapters["fake"]
			}
			configure(f.core, f.run)
			f.core.Workspaces = pendingWorkDir{workDir: f.core.Workspaces.(workDir), seed: func(dir string) { seedPendingWork(t, dir) }}
			f.start("tool held 3s\nreply original-completed")
			waitFor(t, "the held original turn", 10*time.Second, f.has("tool_started", 1))
			var dir string
			if err := f.st.DB.QueryRow(`SELECT workspace FROM threads WHERE id=?`, int64(thread)).Scan(&dir); err != nil {
				t.Fatal(err)
			}
			before := pendingWorkFacts(t, dir)
			if sessionState(t, f.st, 1) != "running" {
				t.Fatal("fixture turn ended before the switch request")
			}
			caller := control.Caller{From: ownerFrom, Scopes: []string{"s"}, May: all}
			req := control.SwitchAgentRequest{ID: thread, Key: "preserve-work", Agent: "other"}
			for range 2 {
				if err := f.core.RequestAgentSwitch(ctx, caller, req); err != nil {
					t.Fatal(err)
				}
			}
			for _, key := range []string{"queued-first", "queued-first", "queued-second"} {
				if err := owner(f.core).Send(ctx, thread, key, control.Input{Text: "reply " + key}, control.Interrupt); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.core.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			if len(rec.of(f.root, 1)) != 1 || len(rec.of(f.root, 2)) != 0 {
				t.Fatal("handoff ordering: input reached an agent before the original turn ended")
			}
			assertPendingWork(t, dir, before)

			c, r, st := f.core, f.run, f.st
			if restart == "after commit" {
				waitFor(t, "original completion", 10*time.Second, f.has("turn_ended", 1))
				c.Runner = pendingSwitchCrash{r}
				func() {
					defer func() {
						if p := recover(); p != "pending switch committed before launch" {
							t.Fatalf("replacement crash seam: %v", p)
						}
					}()
					if err := c.ApplyAgentSwitches(ctx); err != nil {
						t.Fatal(err)
					}
					t.Fatal("replacement never reached the crash seam")
				}()
				if counts(t, st)["session_replaced"] != 1 || len(rec.of(f.root, 2)) != 0 {
					t.Fatal("replacement was not committed before launch recovery")
				}
			} else if sessionState(t, st, 1) != "running" {
				t.Fatal("fixture turn ended before recovery before application")
			}
			r.Close()
			nextStore, nextCore, nextRunner, err := build(f.root, o, f.log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { nextRunner.Close(); nextStore.Close() })
			st, c, r = nextStore, nextCore, nextRunner
			configure(c, r)
			if err := r.Reconnect(ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			assertPendingWork(t, dir, before)
			runCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); c.RunAgentSwitches(runCtx) }()
			t.Cleanup(func() { cancel(); <-done })
			waitFor(t, "handoff and queued turns", 30*time.Second, func() bool { return counts(t, st)["turn_ended"] >= 4 })
			cancel()
			<-done
			if err := c.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			given := rec.of(f.root, 2)
			if len(given) != 3 || !strings.HasPrefix(given[0], "[This thread continues here on another agent.") ||
				!strings.Contains(given[0], "The thread's full history is kept by hataori: read it yourself") ||
				!strings.Contains(given[0], "original-completed") || given[1] != "reply queued-first" || given[2] != "reply queued-second" {
				t.Fatalf("handoff ordering: destination inputs: %q", given)
			}
			if got := rec.of(f.root, 1); len(got) != 1 {
				t.Fatalf("original agent received queued input: %q", got)
			}
			events := counts(t, st)
			if events["session_replaced"] != 1 || events["agent_switch"] != 1 || events["stop"] != 0 {
				t.Fatalf("switch events: %v\n%s", events, f.log.String())
			}
			var sessions, pending, held int
			if err := st.DB.QueryRow(`SELECT (SELECT count(*) FROM sessions),(SELECT count(*) FROM pending_agent_switches),(SELECT count(*) FROM agent_switch_inputs)`).Scan(&sessions, &pending, &held); err != nil {
				t.Fatal(err)
			}
			if sessions != 2 || pending != 0 || held != 0 {
				t.Fatalf("sessions=%d pending=%d held=%d", sessions, pending, held)
			}
			var outcome string
			if err := st.DB.QueryRow(`SELECT status FROM turns WHERE session_id=1 ORDER BY id LIMIT 1`).Scan(&outcome); err != nil || outcome != "completion" {
				t.Fatalf("original turn outcome=%q: %v", outcome, err)
			}
			spec, ok, err := host.ReadSpec(StateDir(f.root, 2))
			if err != nil || !ok || spec.Dir != dir {
				t.Fatalf("replacement workspace=%q, want %q (present=%v): %v", spec.Dir, dir, ok, err)
			}
			assertPendingWork(t, dir, before)
		})
	}
}
