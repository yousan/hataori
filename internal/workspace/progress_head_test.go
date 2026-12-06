//go:build linux || darwin

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func wantProgressHead(t *testing.T, got, want progressHead) {
	t.Helper()
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func progressHeadCapture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "progress-head", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProgressHeadParsesCapturedOutput(t *testing.T) {
	for _, c := range []struct {
		file, want string
	}{
		{"rev-parse-sha1-git-2.43.0.txt", "846d28a3f50a517bed6bee21758d1c2673946b41"},
		{"rev-parse-sha256-git-2.43.0.txt", "2e3cecb74181e633dd9de62ed3c232b37d86be670e4a0e2cdda4b62da062bee5"},
	} {
		head, ok := parseProgressHead(progressHeadCapture(t, c.file))
		if !ok || head != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.file, head, ok, c.want)
		}
	}
	if head, ok := parseProgressHead(progressHeadCapture(t, "rev-parse-unborn-git-2.43.0.txt")); ok {
		t.Errorf("an unborn branch's empty output parsed as %q", head)
	}
	if !parseProgressHeadRef(progressHeadCapture(t, "symbolic-ref-unborn-git-2.43.0.txt")) {
		t.Error("an unborn branch's symbolic-ref output did not parse")
	}
}

func TestProgressHeadRefusesMalformedOutput(t *testing.T) {
	sha1 := string(progressHeadCapture(t, "rev-parse-sha1-git-2.43.0.txt"))
	id := strings.TrimSuffix(sha1, "\n")
	for _, out := range []string{
		"",
		"\n",
		id,                             // no newline
		id + "\n\n",                    // two lines
		id + "\n" + id + "\n",          // two IDs
		strings.ToUpper(id) + "\n",     // not git's lowercase
		id[:39] + "\n",                 // short
		id + "0\n",                     // neither SHA-1 nor SHA-256
		id[:39] + "g\n",                // not hex
		" " + id[1:] + "\n",            // not hex
		strings.Repeat("0", 40) + "\n", // the null ID
		strings.Repeat("0", 64) + "\n",
		"HEAD\n",
		"fatal: not a git repository\n",
	} {
		if head, ok := parseProgressHead([]byte(out)); ok {
			t.Errorf("%q parsed as %q", out, head)
		}
	}
	for _, out := range []string{"", "refs/heads/main", "refs/heads/\n", "refs/tags/v1\n", "main\n", "refs/heads/a\nrefs/heads/b\n"} {
		if parseProgressHeadRef([]byte(out)) {
			t.Errorf("symbolic-ref output %q parsed", out)
		}
	}
}

func TestProgressHeadOfABranch(t *testing.T) {
	f := newRepo(t)
	f.write("a", "one\ntwo\nthree\nfour\n")
	f.git(f.clone, "commit", "-q", "-am", "four")
	head := f.git(f.clone, "rev-parse", "HEAD")
	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadKnown, Head: head})
}

func TestProgressHeadOfADetachedHead(t *testing.T) {
	f := newRepo(t)
	f.git(f.clone, "checkout", "-q", "--detach")
	f.write("a", "detached\n")
	f.git(f.clone, "commit", "-q", "-am", "detached")
	head := f.git(f.clone, "rev-parse", "HEAD")
	if f.git(f.clone, "rev-parse", "main") == head {
		t.Fatal("the detached commit is on main")
	}
	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadKnown, Head: head})
}

func TestProgressHeadOfASHA256Repository(t *testing.T) {
	f := newRepo(t)
	dir := filepath.Join(f.home, "sha256")
	f.git(f.home, "init", "-q", "-b", "main", "--object-format=sha256", dir)
	f.git(dir, "commit", "-q", "--allow-empty", "-m", "first")
	head := f.git(dir, "rev-parse", "HEAD")
	if len(head) != 64 {
		t.Fatalf("HEAD is %q", head)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), dir), progressHead{State: progressHeadKnown, Head: head})
}

// A path given through a symbolic link reads the repository it points to.
func TestProgressHeadThroughASymbolicLink(t *testing.T) {
	f := newRepo(t)
	link := filepath.Join(f.home, "link")
	if err := os.Symlink(f.clone, link); err != nil {
		t.Fatal(err)
	}
	head := f.git(f.clone, "rev-parse", "HEAD")
	wantProgressHead(t, observeProgressHead(context.Background(), link), progressHead{State: progressHeadKnown, Head: head})
}

// A repository with no commit yet has no HEAD to compare: it is missing,
// never failed and never known.
func TestProgressHeadOfAnUnbornBranch(t *testing.T) {
	f := newRepo(t)
	dir := filepath.Join(f.home, "unborn")
	f.git(f.home, "init", "-q", "-b", "main", dir)
	wantProgressHead(t, observeProgressHead(context.Background(), dir), progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit})

	// An orphan branch in a repository with commits is the same.
	f.git(f.clone, "checkout", "-q", "--orphan", "fresh")
	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit})
}

func TestProgressHeadWithoutARepository(t *testing.T) {
	f := newRepo(t)
	empty := filepath.Join(f.home, "empty")
	os.Mkdir(empty, 0o700)
	file := filepath.Join(f.home, "file")
	os.WriteFile(file, nil, 0o600)
	sub := filepath.Join(f.clone, "sub")
	os.Mkdir(sub, 0o700)
	for _, dir := range []string{
		filepath.Join(f.home, "gone"),
		filepath.Join(file, "below"),
		empty,
		sub,    // in a repository, but not its top
		f.bare, // a bare repository is no workspace
	} {
		wantProgressHead(t, observeProgressHead(context.Background(), dir), progressHead{State: progressHeadMissing, Reason: progressHeadNoRepository})
	}
}

// A repository that cannot be read is failed, not missing: it may hold work.
func TestProgressHeadOfABrokenRepository(t *testing.T) {
	failed := progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}

	f := newRepo(t)
	if err := os.WriteFile(filepath.Join(f.clone, ".git", "refs", "heads", "main"), []byte("not an object ID\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), failed)

	g := newRepo(t)
	if err := os.WriteFile(filepath.Join(g.clone, ".git", "HEAD"), []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), g.clone), failed)

	h := newRepo(t)
	if err := os.WriteFile(filepath.Join(h.clone, ".git2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(h.clone, ".git"))
	if err := os.WriteFile(filepath.Join(h.clone, ".git"), []byte("gitdir: "+filepath.Join(h.home, "nowhere")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), h.clone), failed)
}

// The caller's environment does not reach git: a GIT_DIR, a work tree or
// configuration from the daemon's environment does not change which
// repository is read or how.
func TestProgressHeadIgnoresTheCallersGitEnvironment(t *testing.T) {
	f := newRepo(t)
	head := f.git(f.clone, "rev-parse", "HEAD")
	other := newRepo(t)
	other.write("a", "other\n")
	other.git(other.clone, "commit", "-q", "-am", "other")
	marker := filepath.Join(f.home, "ran")
	hook := filepath.Join(f.home, "hook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(f.home, "global")
	os.WriteFile(global, []byte("[core]\n\tfsmonitor = "+hook+"\n"), 0o600)

	t.Setenv("GIT_DIR", filepath.Join(other.clone, ".git"))
	t.Setenv("GIT_WORK_TREE", other.clone)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other.clone, ".git", "index"))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor'='"+hook+"'")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", f.home)
	t.Setenv("GIT_CEILING_DIRECTORIES", "")

	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadKnown, Head: head})
	if _, err := os.Lstat(marker); err == nil {
		t.Error("a command from the caller's configuration ran")
	}
}

// Observing changes nothing in the workspace, not even the index's cached
// times, and asks no remote: untracked and staged files, unpushed commits,
// refs, stashes and configuration stay as they were, byte for byte, and so
// does the remote.
func TestProgressHeadChangesNothing(t *testing.T) {
	f := newRepo(t)
	f.write("a", "one\ntwo\nthree\nfour\n")
	f.git(f.clone, "commit", "-q", "-am", "unpushed")
	f.write("s", "stashed\n")
	f.git(f.clone, "add", "s")
	f.git(f.clone, "stash", "-q")
	f.write("b", "staged\n")
	f.git(f.clone, "add", "b")
	f.write("c", "untracked\n")
	f.write("a", "modified\n")
	f.git(f.clone, "tag", "kept")
	f.git(f.clone, "branch", "side")
	// A partial clone would fetch a missing object from the remote, and a
	// configured fsmonitor or hook would run, if the read went near them.
	marker := filepath.Join(f.home, "ran")
	hook := filepath.Join(f.home, "hook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.git(f.clone, "config", "core.repositoryformatversion", "1")
	f.git(f.clone, "config", "extensions.partialClone", "origin")
	f.git(f.clone, "config", "remote.origin.promisor", "true")
	f.git(f.clone, "config", "core.fsmonitor", hook)
	for _, name := range []string{"post-checkout", "post-index-change", "reference-transaction", "pre-auto-gc"} {
		os.Symlink(hook, filepath.Join(f.clone, ".git", "hooks", name))
	}
	// The index is stale: a tracked file's cached times differ.
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(f.clone, "b"), later, later)
	head := f.git(f.clone, "rev-parse", "HEAD")
	before, remote := snapshot(t, f.clone), snapshot(t, f.bare)
	time.Sleep(10 * time.Millisecond) // a write in the same instant would keep the times

	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadKnown, Head: head})

	if after := snapshot(t, f.clone); !mapsEqual(before, after) {
		t.Errorf("the workspace changed:\n%s", snapshotDiff(before, after))
	}
	if after := snapshot(t, f.bare); !mapsEqual(remote, after) {
		t.Errorf("the remote changed:\n%s", snapshotDiff(remote, after))
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Error("a hook or fsmonitor ran")
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

func snapshotDiff(before, after map[string]string) string {
	var lines []string
	for k, v := range before {
		if after[k] != v {
			lines = append(lines, k+": "+v+" -> "+after[k])
		}
	}
	for k, v := range after {
		if _, ok := before[k]; !ok {
			lines = append(lines, k+": new "+v)
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// fakeGit puts a git on PATH that records its arguments and environment and
// then runs script. The real git stays reachable as $REAL_PATH.
func fakeGit(t *testing.T, script string) (dir, calls string) {
	t.Helper()
	f := newRepo(t)
	bin := filepath.Join(f.home, "bin")
	os.Mkdir(bin, 0o700)
	calls = filepath.Join(f.home, "calls")
	body := "#!/bin/sh\n" +
		"REAL_PATH='" + os.Getenv("PATH") + "'\n" +
		"{ echo \"ARGS $*\"; /usr/bin/env | while IFS= read -r l; do echo \"ENV $l\"; done; } >> '" + calls + "'\n" +
		"PATH=\"$REAL_PATH\"\n" + script
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return f.clone, calls
}

// Every git command is a read: rev-parse or symbolic-ref, with the options
// that keep configured commands and transports off, and with an environment
// of only the variables the observation sets.
func TestProgressHeadRunsOnlyReadOnlyGit(t *testing.T) {
	dir, calls := fakeGit(t, `case "$*" in *rev-parse*) exit 1 ;; *symbolic-ref*) echo refs/heads/main ;; esac`)
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("HATAORI_PROGRESS_HEAD_SECRET", "x")
	wantProgressHead(t, observeProgressHead(context.Background(), dir), progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit})

	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	env := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if a, ok := strings.CutPrefix(line, "ARGS "); ok {
			args = append(args, a)
		} else if kv, ok := strings.CutPrefix(line, "ENV "); ok {
			k, _, _ := strings.Cut(kv, "=")
			env[k] = true
		}
	}
	prefix := "-C " + dir + " -c core.fsmonitor=false -c core.hooksPath=" + os.DevNull + " -c protocol.allow=never "
	want := []string{
		prefix + "rev-parse --verify --quiet --end-of-options HEAD",
		prefix + "symbolic-ref --quiet HEAD",
	}
	if !slices.Equal(args, want) {
		t.Errorf("git ran as\n%s\nwant\n%s", strings.Join(args, "\n"), strings.Join(want, "\n"))
	}
	// The shell that runs the fake adds variables of its own; any of git's
	// or the caller's would be the daemon's.
	allowed := map[string]bool{"GIT_CONFIG_NOSYSTEM": true, "GIT_CONFIG_GLOBAL": true, "GIT_ATTR_NOSYSTEM": true,
		"GIT_CEILING_DIRECTORIES": true, "GIT_OPTIONAL_LOCKS": true, "GIT_NO_LAZY_FETCH": true,
		"GIT_NO_REPLACE_OBJECTS": true, "GIT_TERMINAL_PROMPT": true}
	for k := range env {
		if strings.HasPrefix(k, "GIT_") && !allowed[k] || k == "HATAORI_PROGRESS_HEAD_SECRET" || k == "HOME" {
			t.Errorf("git's environment has %s", k)
		}
	}
	for _, k := range []string{"GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_CEILING_DIRECTORIES", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT"} {
		if !env[k] {
			t.Errorf("git's environment lacks %s", k)
		}
	}
}

// What git prints on its standard error, and how it failed, never reaches
// the observation's reason.
func TestProgressHeadKeepsGitsOutputOutOfTheReason(t *testing.T) {
	for _, c := range []struct {
		name, script string
		want         progressHead
	}{
		{"fails", `echo "fatal: secret-in-workspace" >&2; exit 128`, progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}},
		{"killed", `kill -9 $$`, progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}},
		{"prints garbage", `echo secret-in-workspace; exit 0`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"prints too much", `yes secret-in-workspace | head -c 100000; exit 0`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		// Stopped by the bound, not by the time limit.
		{"prints without end", `while :; do echo secret-in-workspace; done`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"symbolic-ref fails", `case "$*" in *rev-parse*) exit 1 ;; esac; echo secret-in-workspace >&2; exit 128`, progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}},
		{"symbolic-ref prints garbage", `case "$*" in *rev-parse*) exit 1 ;; esac; echo secret-in-workspace`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"symbolic-ref prints too much", `case "$*" in *rev-parse*) exit 1 ;; esac; yes refs/heads/x | head -c 100000`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, _ := fakeGit(t, c.script)
			old := progressHeadTimeout
			progressHeadTimeout = 3 * time.Second
			t.Cleanup(func() { progressHeadTimeout = old })
			got := observeProgressHead(context.Background(), dir)
			wantProgressHead(t, got, c.want)
			if strings.Contains(got.Reason, "secret") {
				t.Errorf("the reason %q holds git's output", got.Reason)
			}
		})
	}
}

// A read that does not end in time is stopped, git and what it started
// with it, and is failed.
func TestProgressHeadTimesOut(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "pid")
	dir, _ := fakeGit(t, `sleep 60 & echo $$ > '`+pidfile+`'; wait`)
	old := progressHeadTimeout
	// Long enough for a slow machine to start the fake and write its pid.
	progressHeadTimeout = 2 * time.Second
	t.Cleanup(func() { progressHeadTimeout = old })

	start := time.Now()
	wantProgressHead(t, observeProgressHead(context.Background(), dir), progressHead{State: progressHeadFailed, Reason: progressHeadTimedOut})
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the read took %v", d)
	}
	checkMirrorGroupGone(t, pidfile)
}

// The caller's cancellation stops the read and is reported as such.
func TestProgressHeadIsInterrupted(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "pid")
	dir, calls := fakeGit(t, `sleep 60 & echo $$ > '`+pidfile+`'; wait`)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { // cancel once git has started what it would leave behind, not while it forks
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if b, err := os.ReadFile(pidfile); err == nil && strings.HasSuffix(string(b), "\n") {
				break
			}
		}
		cancel()
	}()

	start := time.Now()
	wantProgressHead(t, observeProgressHead(ctx, dir), progressHead{State: progressHeadFailed, Reason: progressHeadInterrupted})
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the read took %v", d)
	}
	checkMirrorGroupGone(t, pidfile)

	// Cancelled before it starts, it runs nothing.
	os.Remove(calls)
	wantProgressHead(t, observeProgressHead(ctx, dir), progressHead{State: progressHeadFailed, Reason: progressHeadInterrupted})
	if _, err := os.Lstat(calls); err == nil {
		t.Error("git ran after the cancellation")
	}
}
