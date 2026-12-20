//go:build linux || darwin

package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// This file reads which commit a local workspace's HEAD names, for the loop
// guard's progress facts (#1739): one observation of one path the caller
// chose. The caller binds it to a scope, session, turn and workspace; this
// reads nothing else. ObserveTurnHead (turn_head.go) is its caller.
//
// The read changes nothing and asks no remote. git runs with an environment
// built here, not the daemon's: no system or global configuration, the
// path's own .git as the repository and nothing that points it at another
// one or another object store, no prompt. It runs config, show-ref,
// symbolic-ref and cat-file -t only, which read configuration, refs and an
// object's type and run no hook, filter, fsmonitor or maintenance.
//
// A partial clone is not read: show-ref and cat-file would fetch a missing
// object from its promisor remote with git that does not know
// GIT_NO_LAZY_FETCH. Transports are refused anyway.
//
// HEAD is read as the ref HEAD itself: rev-parse would fall back to a tag or
// branch named HEAD when HEAD has no commit yet.

type progressHeadState string

const (
	progressHeadKnown   progressHeadState = "known"
	progressHeadMissing progressHeadState = "missing" // no repository at the path, or no commit yet
	progressHeadFailed  progressHeadState = "failed"  // the read failed, was interrupted or printed something unexpected
)

// Reasons for an observation that is not known. They are the only text an
// observation carries: never git's output, its error, or anything read from
// the workspace.
const (
	progressHeadNoRepository = "no repository"
	progressHeadNoCommit     = "no commit yet"
	progressHeadInterrupted  = "interrupted"
	progressHeadTimedOut     = "timed out"
	progressHeadGitFailed    = "git failed"
	progressHeadMalformed    = "unexpected git output"
	progressHeadNotCommit    = "HEAD names no commit"
	progressHeadPartialClone = "partial clone unsupported"
	progressHeadUnreadable   = "workspace unreadable"
)

// progressHead is one read of a workspace's HEAD. Head is the commit object
// ID that HEAD names, set only when State is known; Reason says why it is
// not known.
type progressHead struct {
	State  progressHeadState
	Head   string
	Reason string
}

var (
	// progressHeadTimeout bounds one observation, all its git commands together.
	progressHeadTimeout = 10 * time.Second
	// progressHeadMaxOutput bounds what one git command may print: a SHA-256
	// object ID or a ref name with room to spare. More is malformed.
	progressHeadMaxOutput = 4096
)

// observeProgressHead reads which commit the repository at the top of dir
// has checked out. A path that is not there, or holds no .git, is missing;
// so is a repository with no commit yet. Anything else that keeps the commit
// from being read exactly is failed.
func observeProgressHead(ctx context.Context, dir string) progressHead {
	if ctx.Err() != nil {
		return progressHead{State: progressHeadFailed, Reason: progressHeadInterrupted}
	}
	bounded, cancel := context.WithTimeout(ctx, progressHeadTimeout)
	defer cancel()
	fail := func(reason string) progressHead {
		switch {
		case ctx.Err() != nil:
			reason = progressHeadInterrupted
		case bounded.Err() != nil:
			reason = progressHeadTimedOut
		}
		return progressHead{State: progressHeadFailed, Reason: reason}
	}

	// The reading runs apart, so that a file system that stops answering,
	// where the path or git is looked up, cannot hold the observation past
	// its time; the reading is left to end on its own, and starts no git
	// once the time is up.
	read := make(chan progressHead, 1)
	lookup := progressHeadLookup
	go func() { read <- readProgressHead(bounded, fail, lookup, dir) }()
	select {
	case <-bounded.Done():
		return fail(progressHeadGitFailed)
	case r := <-read:
		// The result may have come as the time ran out or the caller
		// cancelled; it does not count then.
		if bounded.Err() != nil {
			return fail(progressHeadGitFailed)
		}
		return r
	}
}

// readProgressHead is observeProgressHead's reading, within bounded; fail
// makes its failed results.
func readProgressHead(bounded context.Context, fail func(string) progressHead, lookup func(string) progressHeadPath, dir string) progressHead {
	p := lookup(dir)
	switch {
	case bounded.Err() != nil: // wins over what the lookup found
		return fail(progressHeadUnreadable)
	case p.reason == progressHeadNoRepository:
		return progressHead{State: progressHeadMissing, Reason: p.reason}
	case p.reason != "":
		return progressHead{State: progressHeadFailed, Reason: p.reason}
	}
	abs := p.abs

	g := progressHeadGit{dir: abs, env: progressHeadEnv(abs)}

	// A repository with a promisor remote is a partial clone. Exit 1: none.
	// The commands below read the configuration again, so a promisor added
	// in between is not seen here; git then cannot start the fetch (see
	// progressHeadEnv), whether or not it knows GIT_NO_LAZY_FETCH.
	out, code, err := g.run(bounded, "config", "--name-only", "--get-regexp", progressHeadPromisorKeys)
	switch {
	case err == nil:
		return fail(progressHeadPartialClone)
	case code != 1:
		return fail(progressHeadReason(err))
	case len(out) > 0:
		return fail(progressHeadMalformed)
	}

	// Exit 1 with --quiet: HEAD names nothing. An ID whose object is not
	// there exits 128.
	out, code, err = g.run(bounded, "show-ref", "--verify", "--quiet", "HEAD")
	switch {
	case len(out) > 0: // --quiet prints nothing, whether it finds HEAD or not
		return fail(progressHeadMalformed)
	case err != nil && code == 1:
		// No commit yet only when HEAD is a branch that does not exist; a
		// branch that exists but cannot be read makes symbolic-ref fail.
		out, _, err := g.run(bounded, "symbolic-ref", "--quiet", "HEAD")
		if err != nil {
			return fail(progressHeadReason(err))
		}
		if !parseProgressHeadRef(out) {
			return fail(progressHeadMalformed)
		}
		return progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit}
	case err != nil:
		return fail(progressHeadReason(err))
	}

	out, _, err = g.run(bounded, "show-ref", "--verify", "--hash", "HEAD")
	if err != nil {
		return fail(progressHeadReason(err))
	}
	head, ok := parseProgressHead(out)
	if !ok {
		return fail(progressHeadMalformed)
	}
	// HEAD names an object, but only a commit is a HEAD to compare.
	out, _, err = g.run(bounded, "cat-file", "-t", head)
	if err != nil {
		return fail(progressHeadReason(err))
	}
	if !parseProgressHeadType(out) {
		return fail(progressHeadNotCommit)
	}
	if bounded.Err() != nil { // stopped after git finished: still no answer
		return fail(progressHeadGitFailed)
	}
	return progressHead{State: progressHeadKnown, Head: head}
}

// progressHeadPath is where a workspace's repository is, or why none is
// read there: progressHeadNoRepository, or progressHeadUnreadable.
type progressHeadPath struct {
	abs    string
	reason string
}

// progressHeadLookup finds the directory that holds dir's .git. Tests
// replace it to stand for a file system that stops answering.
var progressHeadLookup = func(dir string) progressHeadPath {
	// Symbolic links resolve before "..", as they do when git opens the
	// path; filepath.Abs would drop "link/.." without following link.
	path := dir
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return progressHeadPath{reason: progressHeadUnreadable}
		}
		path = wd + string(filepath.Separator) + path
	}
	abs, err := filepath.EvalSymlinks(path)
	if missing(err) {
		return progressHeadPath{reason: progressHeadNoRepository}
	} else if err != nil {
		return progressHeadPath{reason: progressHeadUnreadable}
	}
	// git looks for the repository in dir only, so without .git in dir
	// there is none to read. A bare repository is not a workspace.
	if _, err := os.Lstat(filepath.Join(abs, ".git")); missing(err) {
		return progressHeadPath{reason: progressHeadNoRepository}
	} else if err != nil {
		return progressHeadPath{reason: progressHeadUnreadable}
	}
	return progressHeadPath{abs: abs}
}

// progressHeadPromisorKeys matches the configuration that gives a repository
// a promisor remote, from which git fetches objects it lacks: git registers
// one for each of these keys, also for an empty remote name and for none.
const progressHeadPromisorKeys = `^(extensions\.partialclone|remote\.(.*\.)?(promisor|partialclonefilter))$`

// progressHeadEnv is the whole environment of the observation's git
// commands. git itself is found on the daemon's PATH, but the commands get
// none of the daemon's variables.
func progressHeadEnv(dir string) []string {
	env := []string{
		"LC_ALL=C",
		// No configuration but the repository's own and the options below:
		// none from the system, the user or the caller's GIT_CONFIG_*.
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1",
		// The repository is dir's own .git, a directory or a gitfile; git
		// looks for none elsewhere, not in a directory above.
		"GIT_DIR=" + filepath.Join(dir, ".git"),
		"GIT_OPTIONAL_LOCKS=0",
		// A partial clone's missing object is not fetched: git that knows
		// GIT_NO_LAZY_FETCH does not try, and an empty GIT_ALLOW_PROTOCOL
		// refuses every transport over the repository's protocol.*.allow
		// for git that does not.
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_TERMINAL_PROMPT=0",
		// git finds the programs it starts, such as the fetch of a partial
		// clone's missing object, in its exec path and on PATH. Neither
		// holds any, so git starts none, whatever its version: it fails
		// before it forks. The commands below are built in and start none.
		"GIT_EXEC_PATH=" + os.DevNull,
		"PATH=" + os.DevNull,
	}
	return env
}

type progressHeadGit struct {
	dir string
	env []string
}

// errProgressHeadOutput stops a git command that prints more than an
// observation can hold.
var errProgressHeadOutput = errors.New("workspace: git printed too much")

// run runs one read-only git command in g.dir and returns what it printed,
// also when it failed. Its standard error is discarded; the error says only
// how it ended, and the exit code is set when git ran and failed.
func (g progressHeadGit) run(ctx context.Context, args ...string) ([]byte, int, error) {
	full := append([]string{"-C", g.dir,
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "protocol.allow=never",
	}, args...)
	cmd := gitCommand(ctx, full...)
	cmd.Env = g.env
	out := &boundedBuffer{max: progressHeadMaxOutput}
	cmd.Stdout = out // stdin and stderr are the null device
	err := cmd.Run()
	if out.full {
		return nil, -1, errProgressHeadOutput
	}
	if err != nil {
		code := -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		return out.buf, code, err
	}
	return out.buf, 0, nil
}

// progressHeadReason names how a git command that did not succeed ended.
func progressHeadReason(err error) string {
	if errors.Is(err, errProgressHeadOutput) {
		return progressHeadMalformed
	}
	return progressHeadGitFailed
}

// parseProgressHead reads show-ref --hash's output: one object ID, SHA-1 or
// SHA-256, in lowercase hex, and a newline.
func parseProgressHead(out []byte) (string, bool) {
	s, ok := strings.CutSuffix(string(out), "\n")
	if !ok || len(s) != 40 && len(s) != 64 {
		return "", false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	if strings.Trim(s, "0") == "" {
		return "", false // the null ID names no commit
	}
	return s, true
}

// parseProgressHeadRef reads symbolic-ref's output: one branch name and a
// newline.
func parseProgressHeadRef(out []byte) bool {
	s, ok := strings.CutSuffix(string(out), "\n")
	return ok && strings.HasPrefix(s, "refs/heads/") && len(s) > len("refs/heads/") &&
		!strings.ContainsAny(s, "\n\x00")
}

// parseProgressHeadType reads cat-file -t's output and says whether it names
// a commit.
func parseProgressHeadType(out []byte) bool {
	return string(out) == "commit\n"
}

// boundedBuffer keeps what is written to it up to max bytes. The write that
// would go past it fails, which closes the pipe, so git stops writing.
type boundedBuffer struct {
	max  int
	buf  []byte
	full bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(b.buf)+len(p) > b.max {
		b.full = true
		return 0, errProgressHeadOutput
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}
