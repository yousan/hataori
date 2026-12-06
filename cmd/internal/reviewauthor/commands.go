package reviewauthor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/forge"
)

// Command is injected in tests. Callers supply a trusted executable search
// path/configuration; this component never changes credentials or executes
// repository code. No shell, hook, fetch, checkout, build or test is run.
type Command func(context.Context, string, []string, []byte) ([]byte, error)

type boundedOutput struct{ bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 4<<20 {
		return 0, errors.New("command output limit exceeded")
	}
	return b.Buffer.Write(p)
}

// RunCommand never returns raw command errors or stderr (which may carry
// credentials, workspace paths or private configuration details).
func RunCommand(ctx context.Context, name string, args []string, input []byte) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Stdin = bytes.NewReader(input)
	c.Stderr = io.Discard
	var out boundedOutput
	c.Stdout = &out
	if name == "git" {
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "GIT_") {
				c.Env = append(c.Env, v)
			}
		}
		c.Env = append(c.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	}
	if err := c.Run(); err != nil {
		return nil, errors.New("author command failed")
	}
	return out.Bytes(), nil
}

func ReadCheckout(ctx context.Context, s Source, run Command) (Checkout, error) {
	read := func(args ...string) (string, error) {
		fixed := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-C", s.Workspace}
		b, err := run(ctx, "git", append(fixed, args...), nil)
		if err != nil {
			return "", ErrBinding
		}
		v := strings.TrimSuffix(string(b), "\n")
		if v == "" || strings.ContainsAny(v, "\r\n\x00") {
			return "", ErrBinding
		}
		return v, nil
	}
	root, err := read("rev-parse", "--show-toplevel")
	if err != nil {
		return Checkout{}, ErrBinding
	}
	actual, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Checkout{}, ErrBinding
	}
	expected, err := filepath.EvalSymlinks(s.Workspace)
	if err != nil || actual != expected {
		return Checkout{}, ErrBinding
	}
	// The bounded entry supports self-contained clones only. A worker-written
	// gitdir/common-dir redirect must not substitute a different checkout.
	gitDir := filepath.Join(expected, ".git")
	st, err := os.Lstat(gitDir)
	if err != nil || !st.IsDir() {
		return Checkout{}, ErrBinding
	}
	for _, args := range [][]string{{"rev-parse", "--absolute-git-dir"}, {"rev-parse", "--path-format=absolute", "--git-common-dir"}} {
		v, err := read(args...)
		if err != nil {
			return Checkout{}, ErrBinding
		}
		resolved, err := filepath.EvalSymlinks(v)
		if err != nil || resolved != gitDir {
			return Checkout{}, ErrBinding
		}
	}
	branch, err := read("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return Checkout{}, ErrBinding
	}
	head, err := read("rev-parse", "--verify", "HEAD")
	if err != nil || !fullSHA.MatchString(head) {
		return Checkout{}, ErrBinding
	}
	remote, err := read("config", "--local", "--get-all", "remote.origin.url")
	if err != nil {
		return Checkout{}, ErrBinding
	}
	repo, err := Repository(remote)
	if err != nil {
		return Checkout{}, ErrBinding
	}
	return Checkout{repo, branch, head}, nil
}

// GitHub uses the caller's existing gh authentication. It does not obtain a
// daemon forge token, read a secret or change gh configuration. Its sole write
// is addition/deletion of the fixed author label on a verified PR.
type GitHub struct{ Run Command }

func githubPath(repo string, number int, kind string) (string, error) {
	if _, err := forge.ParseRepo(repo); err != nil || number <= 0 {
		return "", ErrBinding
	}
	return "repos/" + repo + "/" + kind + "/" + strconv.Itoa(number), nil
}

func (g GitHub) Pull(ctx context.Context, repo string, number int) (Pull, error) {
	path, err := githubPath(repo, number, "pulls")
	if err != nil {
		return Pull{}, err
	}
	b, err := g.Run(ctx, "gh", []string{"api", "--hostname", "github.com", "--method", "GET", path}, nil)
	if err != nil {
		return Pull{}, ErrRemote
	}
	return DecodePull(b)
}

func (g GitHub) ClaudeLabel(ctx context.Context, repo string, number int, present bool) error {
	path, err := githubPath(repo, number, "issues")
	if err != nil {
		return err
	}
	method := "DELETE"
	path += "/labels/agent%3Aclaude-code"
	var body []byte
	if present {
		method = "POST"
		path = strings.TrimSuffix(path, "/agent%3Aclaude-code")
		body = []byte(`{"labels":["agent:claude-code"]}`)
	}
	args := []string{"api", "--hostname", "github.com", "--method", method, path}
	if present {
		args = append(args, "--input", "-")
	}
	if _, err := g.Run(ctx, "gh", args, body); err != nil {
		return ErrRemote
	}
	return nil
}
