package reviewauthor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReadCheckoutBindsActualRootBranchAndCommitWithoutGitEnvironmentOverrides(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		b, err := RunCommand(ctx, "git", append([]string{"-C", workspace}, args...), nil)
		if err != nil {
			t.Fatalf("git fixture %v: %v", args, err)
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "--initial-branch=fixture-branch")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Fixture")
	git("remote", "add", "origin", "https://github.com/yousan/hataori.git")
	head := git("rev-parse", "HEAD")
	// An inherited Git override must not redirect the command to a different
	// repository or turn the recorded workspace into a bare repository.
	t.Setenv("GIT_DIR", filepath.Join(workspace, "missing-private-git-dir"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.bare")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	s := Source{Workspace: workspace}
	c, err := ReadCheckout(ctx, s, RunCommand)
	if err != nil || c != (Checkout{"yousan/hataori", "fixture-branch", head}) {
		t.Fatalf("checkout=%+v error=%v", c, err)
	}
	subdir := filepath.Join(workspace, "subdir")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCheckout(ctx, Source{Workspace: subdir}, RunCommand); err != ErrBinding {
		t.Fatal("accepted a containing repository instead of the recorded root")
	}
	git("checkout", "--detach", "HEAD")
	if _, err := ReadCheckout(ctx, s, RunCommand); err != ErrBinding {
		t.Fatal("accepted a detached head")
	}
	git("checkout", "fixture-branch")
	git("config", "--add", "remote.origin.url", "https://github.com/other/project")
	if _, err := ReadCheckout(ctx, s, RunCommand); err != ErrBinding {
		t.Fatal("accepted ambiguous origin URLs")
	}
	git("config", "--unset-all", "remote.origin.url")
	git("config", "--add", "remote.origin.url", "https://credential@example.invalid/owner/repo")
	if _, err := ReadCheckout(ctx, s, RunCommand); err != ErrBinding {
		t.Fatal("accepted a credentialed/untrusted origin")
	}
	git("remote", "set-url", "origin", "https://github.com/yousan/hataori.git")
	redirect := filepath.Join(workspace, ".git-redirect")
	if err := os.Rename(filepath.Join(workspace, ".git"), redirect); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".git"), []byte("gitdir: "+redirect+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCheckout(ctx, s, RunCommand); err != ErrBinding {
		t.Fatal("accepted a redirected Git directory")
	}
}

func TestReadCheckoutCommandsCannotInvokeRepositoryHooks(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0700); err != nil {
		t.Fatal(err)
	}
	p := capturedPull(t)
	answers := []string{root, gitDir, gitDir, p.Head.Ref, p.Head.SHA, "https://github.com/" + p.Base.Repo.FullName}
	reads := 0
	_, err := ReadCheckout(context.Background(), Source{Workspace: root}, func(_ context.Context, name string, args []string, input []byte) ([]byte, error) {
		prefix := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-C", root}
		if name != "git" || len(args) < len(prefix) || !reflect.DeepEqual(args[:len(prefix)], prefix) || len(input) != 0 || reads >= len(answers) {
			t.Fatal("unsafe Git invocation")
		}
		answer := answers[reads]
		reads++
		return []byte(answer + "\n"), nil
	})
	if err != nil || reads != len(answers) {
		t.Fatal("could not read binding with fixed safe Git flags")
	}
}

func TestGitHubAdapterOnlyMutatesTheOneLabel(t *testing.T) {
	var calls [][]string
	var bodies []string
	g := GitHub{Run: func(_ context.Context, name string, args []string, b []byte) ([]byte, error) {
		if name != "gh" {
			t.Fatal("unexpected executable")
		}
		calls = append(calls, args)
		bodies = append(bodies, string(b))
		if args[4] == "GET" {
			return os.ReadFile("testdata/pull-1251.json")
		}
		return nil, nil
	}}
	ctx := context.Background()
	if _, err := g.Pull(ctx, "yousan/hataori", 1251); err != nil {
		t.Fatal(err)
	}
	if err := g.ClaudeLabel(ctx, "yousan/hataori", 1251, true); err != nil {
		t.Fatal(err)
	}
	if err := g.ClaudeLabel(ctx, "yousan/hataori", 1251, false); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"api", "--hostname", "github.com", "--method", "GET", "repos/yousan/hataori/pulls/1251"},
		{"api", "--hostname", "github.com", "--method", "POST", "repos/yousan/hataori/issues/1251/labels", "--input", "-"},
		{"api", "--hostname", "github.com", "--method", "DELETE", "repos/yousan/hataori/issues/1251/labels/agent%3Aclaude-code"},
	}
	if !reflect.DeepEqual(calls, want) || bodies[1] != `{"labels":["agent:claude-code"]}` || bodies[0] != "" || bodies[2] != "" {
		t.Fatalf("unexpected request: %v %v", calls, bodies)
	}
	for _, repo := range []string{"../other/repo", "https://evil.test", "owner/repo?query=1"} {
		if g.ClaudeLabel(ctx, repo, 1251, true) != ErrBinding {
			t.Fatal("accepted arbitrary API path")
		}
	}
	if len(calls) != 3 {
		t.Fatal("invalid target reached command")
	}
	g.Run = func(context.Context, string, []string, []byte) ([]byte, error) {
		return nil, errors.New("private-token private-path")
	}
	if err := g.ClaudeLabel(ctx, "yousan/hataori", 1251, true); err != ErrRemote || strings.Contains(err.Error(), "private") {
		t.Fatal("leaked transport error")
	}
}
