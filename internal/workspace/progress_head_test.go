//go:build linux || darwin

package workspace

import (
	"context"
	"os"
	"os/exec"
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
		{"show-ref-sha1-git-2.43.0.txt", "846d28a3f50a517bed6bee21758d1c2673946b41"},
		{"show-ref-sha256-git-2.43.0.txt", "2e3cecb74181e633dd9de62ed3c232b37d86be670e4a0e2cdda4b62da062bee5"},
	} {
		head, ok := parseProgressHead(progressHeadCapture(t, c.file))
		if !ok || head != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.file, head, ok, c.want)
		}
	}
	if !parseProgressHeadType(progressHeadCapture(t, "cat-file-commit-git-2.43.0.txt")) {
		t.Error("a commit's type did not parse as a commit")
	}
	if parseProgressHeadType(progressHeadCapture(t, "cat-file-blob-git-2.43.0.txt")) {
		t.Error("a blob's type parsed as a commit")
	}
	if !parseProgressHeadRef(progressHeadCapture(t, "symbolic-ref-unborn-git-2.43.0.txt")) {
		t.Error("an unborn branch's symbolic-ref output did not parse")
	}
}

func TestProgressHeadRefusesMalformedOutput(t *testing.T) {
	sha1 := string(progressHeadCapture(t, "show-ref-sha1-git-2.43.0.txt"))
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
	for _, out := range []string{"", "commit", "commit\n\n", "Commit\n", "tag\n", "tree\n", "commit\ncommit\n"} {
		if parseProgressHeadType([]byte(out)) {
			t.Errorf("cat-file output %q parsed as a commit", out)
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

	// The link resolves before "..": link/../clone is the clone beside the
	// link's target, not the one beside the link.
	g := newRepo(t)
	g.write("a", "beside the target\n")
	g.git(g.clone, "commit", "-q", "-am", "target")
	beside := filepath.Join(f.home, "beside")
	if err := os.Mkdir(beside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(g.home, "work"), filepath.Join(beside, "link")); err != nil {
		t.Fatal(err)
	}
	f.git(f.home, "clone", "-q", f.bare, filepath.Join(beside, "clone")) // beside the link: the wrong repository
	want := g.git(g.clone, "rev-parse", "HEAD")
	if want == head {
		t.Fatal("both repositories are at one commit")
	}
	dotdot := filepath.Join(beside, "link") + string(filepath.Separator) + ".." + string(filepath.Separator) + "clone"
	wantProgressHead(t, observeProgressHead(context.Background(), dotdot), progressHead{State: progressHeadKnown, Head: want})
}

// A repository with no commit yet has no HEAD to compare: it is missing,
// never failed and never known.
func TestProgressHeadOfAnUnbornBranch(t *testing.T) {
	f := newRepo(t)
	dir := filepath.Join(f.home, "unborn")
	f.git(f.home, "init", "-q", "-b", "main", dir)
	wantProgressHead(t, observeProgressHead(context.Background(), dir), progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit})

	// An orphan branch in a repository with commits is the same, even when a
	// tag or a branch is named HEAD: that names a commit, but not HEAD's.
	f.git(f.clone, "update-ref", "refs/tags/HEAD", "main")
	f.git(f.clone, "update-ref", "refs/heads/HEAD", "main")
	f.git(f.clone, "checkout", "-q", "--orphan", "fresh")
	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit})
}

// A linked worktree's .git is a file that points at its repository.
func TestProgressHeadOfALinkedWorktree(t *testing.T) {
	f := newRepo(t)
	wt := filepath.Join(f.home, "linked")
	f.git(f.clone, "worktree", "add", "-q", "--detach", wt)
	f.write("a", "main moves on\n")
	f.git(f.clone, "commit", "-q", "-am", "main")
	head := f.git(wt, "rev-parse", "HEAD")
	if f.git(f.clone, "rev-parse", "HEAD") == head {
		t.Fatal("the worktree is at main's commit")
	}
	wantProgressHead(t, observeProgressHead(context.Background(), wt), progressHead{State: progressHeadKnown, Head: head})
}

// HEAD that names an object that is not a commit, or not there, names no
// commit: failed, never known.
func TestProgressHeadOfAHeadThatNamesNoCommit(t *testing.T) {
	f := newRepo(t)
	blob := f.git(f.clone, "hash-object", "-w", "a")
	if err := os.WriteFile(filepath.Join(f.clone, ".git", "HEAD"), []byte(blob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadFailed, Reason: progressHeadNotCommit})

	g := newRepo(t)
	blob = g.git(g.clone, "hash-object", "-w", "a")
	if err := os.WriteFile(filepath.Join(g.clone, ".git", "refs", "heads", "main"), []byte(blob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), g.clone), progressHead{State: progressHeadFailed, Reason: progressHeadNotCommit})

	h := newRepo(t)
	if err := os.WriteFile(filepath.Join(h.clone, ".git", "HEAD"), []byte(strings.Repeat("1", 40)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), h.clone), progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed})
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

	// An empty .git inside another repository is not that repository, even
	// when the path holds the separator of git's path lists.
	k := newRepo(t)
	outer := filepath.Join(k.home, "repo:copy")
	k.git(k.home, "clone", "-q", k.clone, outer)
	inner := filepath.Join(outer, "inner")
	if err := os.MkdirAll(filepath.Join(inner, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	wantProgressHead(t, observeProgressHead(context.Background(), inner), failed)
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
	// A configured fsmonitor or hook would run if the read went near them.
	marker := filepath.Join(f.home, "ran")
	hook := filepath.Join(f.home, "hook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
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

// A partial clone is not read: with git that does not know GIT_NO_LAZY_FETCH,
// reading a missing object would start a fetch from the promisor remote, even
// with HEAD's own object missing and the remote's transport allowed.
// newPartialCloneMissingHead makes a clone whose configuration has keys,
// whose remote is reachable over file://, and whose HEAD names a commit that
// only the remote has.
func newPartialCloneMissingHead(t *testing.T, keys ...string) *repoFixture {
	t.Helper()
	f := newRepo(t)
	work := filepath.Join(f.home, "work")
	if err := os.WriteFile(filepath.Join(work, "a"), []byte("only on the remote\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(work, "commit", "-q", "-am", "remote only")
	f.git(work, "push", "-q", f.bare, "main")
	head := f.git(work, "rev-parse", "HEAD")
	for i := 0; i < len(keys); i += 2 {
		f.git(f.clone, "config", keys[i], keys[i+1])
	}
	f.git(f.clone, "config", "protocol.file.allow", "always")
	if err := os.WriteFile(filepath.Join(f.clone, ".git", "HEAD"), []byte(head+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// A promisor remote that appears after the partial-clone check, read by a
// git that ignores GIT_NO_LAZY_FETCH, still starts no fetch: the git below
// finds no promisor at the check, as if it were added later, and drops
// GIT_NO_LAZY_FETCH, as git before 2.44 does.
func TestProgressHeadStartsNoFetchForALatePromisor(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f := newPartialCloneMissingHead(t, "remote.origin.promisor", "true")
	trace := filepath.Join(f.home, "trace")
	bin := filepath.Join(f.home, "bin")
	os.Mkdir(bin, 0o700)
	script := "#!/bin/sh\n" +
		`case "$*" in *" config "*) exit 1 ;; esac` + "\n" +
		"unset GIT_NO_LAZY_FETCH\n" +
		"GIT_TRACE='" + trace + "' exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	before, remote := snapshot(t, f.clone), snapshot(t, f.bare)

	got := observeProgressHead(context.Background(), f.clone)
	if got.State == progressHeadKnown {
		t.Errorf("got %+v, want no known HEAD", got)
	}
	b, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "show-ref") {
		t.Fatalf("git did not read HEAD:\n%s", b)
	}
	if strings.Contains(string(b), "built-in: git fetch") {
		t.Errorf("git started a fetch:\n%s", b)
	}
	if after := snapshot(t, f.clone); !mapsEqual(before, after) {
		t.Errorf("the workspace changed:\n%s", snapshotDiff(before, after))
	}
	if after := snapshot(t, f.bare); !mapsEqual(remote, after) {
		t.Errorf("the remote changed:\n%s", snapshotDiff(remote, after))
	}
}

func TestProgressHeadFetchesNothing(t *testing.T) {
	for _, keys := range [][]string{
		{"core.repositoryformatversion", "1", "extensions.partialClone", "origin"},
		{"remote.origin.promisor", "true"},
		{"remote.origin.partialclonefilter", "blob:none"},
		{"remote..promisor", "true"},
		{"remote.promisor", "true"},
	} {
		f := newPartialCloneMissingHead(t, keys...)
		before, remote := snapshot(t, f.clone), snapshot(t, f.bare)

		wantProgressHead(t, observeProgressHead(context.Background(), f.clone), progressHead{State: progressHeadFailed, Reason: progressHeadPartialClone})

		if after := snapshot(t, f.clone); !mapsEqual(before, after) {
			t.Errorf("%v: the workspace changed:\n%s", keys, snapshotDiff(before, after))
		}
		if after := snapshot(t, f.bare); !mapsEqual(remote, after) {
			t.Errorf("%v: the remote changed:\n%s", keys, snapshotDiff(remote, after))
		}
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
// then runs script. The real git stays reachable as $REAL_PATH. Unless script
// handles config itself, config finds no promisor remote.
func fakeGit(t *testing.T, script string) (dir, calls string) {
	t.Helper()
	f := newRepo(t)
	bin := filepath.Join(f.home, "bin")
	os.Mkdir(bin, 0o700)
	calls = filepath.Join(f.home, "calls")
	if !strings.Contains(script, "config") {
		script = `case "$*" in *" config "*) exit 1 ;; esac` + "\n" + script
	}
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

// Every git command is a read: config, show-ref, symbolic-ref or cat-file -t, with
// the options that keep configured commands and transports off, and with an
// environment of only the variables the observation sets.
func TestProgressHeadRunsOnlyReadOnlyGit(t *testing.T) {
	id := strings.TrimSuffix(string(progressHeadCapture(t, "show-ref-sha1-git-2.43.0.txt")), "\n")
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("HATAORI_PROGRESS_HEAD_SECRET", "x")
	cfg := "config --name-only --get-regexp " + progressHeadPromisorKeys
	for _, c := range []struct {
		name, script string
		want         progressHead
		args         []string
	}{
		{"known", `case "$*" in *--quiet*) ;; *show-ref*) echo ` + id + ` ;; *cat-file*) echo commit ;; esac`,
			progressHead{State: progressHeadKnown, Head: id},
			[]string{cfg, "show-ref --verify --quiet HEAD", "show-ref --verify --hash HEAD", "cat-file -t " + id}},
		{"no commit yet", `case "$*" in *show-ref*) exit 1 ;; *symbolic-ref*) echo refs/heads/main ;; esac`,
			progressHead{State: progressHeadMissing, Reason: progressHeadNoCommit},
			[]string{cfg, "show-ref --verify --quiet HEAD", "symbolic-ref --quiet HEAD"}},
		{"partial clone", `case "$*" in *" config "*) echo remote.origin.promisor ;; *) echo secret-in-workspace ;; esac`,
			progressHead{State: progressHeadFailed, Reason: progressHeadPartialClone},
			[]string{cfg}},
	} {
		// git is given the repository's canonical path, whether the caller
		// names it as it is or through a symbolic link, as the platform's
		// temporary directory may be.
		for _, through := range []string{"as given", "through a link"} {
			t.Run(c.name+"/"+through, func(t *testing.T) {
				dir, calls := fakeGit(t, c.script)
				in := dir
				if through == "through a link" {
					in = filepath.Join(t.TempDir(), "link")
					if err := os.Symlink(dir, in); err != nil {
						t.Fatal(err)
					}
				}
				wantProgressHead(t, observeProgressHead(context.Background(), in), c.want)
				dir, err := filepath.EvalSymlinks(dir)
				if err != nil {
					t.Fatal(err)
				}

				b, err := os.ReadFile(calls)
				if err != nil {
					t.Fatal(err)
				}
				var args []string
				env := map[string]string{}
				for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
					if a, ok := strings.CutPrefix(line, "ARGS "); ok {
						args = append(args, a)
					} else if kv, ok := strings.CutPrefix(line, "ENV "); ok {
						k, v, _ := strings.Cut(kv, "=")
						env[k] = v
					}
				}
				prefix := "-C " + dir + " -c core.fsmonitor=false -c core.hooksPath=" + os.DevNull + " -c protocol.allow=never "
				var want []string
				for _, a := range c.args {
					want = append(want, prefix+a)
				}
				if !slices.Equal(args, want) {
					t.Errorf("git ran as\n%s\nwant\n%s", strings.Join(args, "\n"), strings.Join(want, "\n"))
				}
				// The shell that runs the fake adds variables of its own; any of
				// git's or the caller's would be the daemon's.
				allowed := map[string]bool{"GIT_EXEC_PATH": true, "GIT_CONFIG_NOSYSTEM": true, "GIT_CONFIG_GLOBAL": true, "GIT_ATTR_NOSYSTEM": true,
					"GIT_DIR": true, "GIT_OPTIONAL_LOCKS": true, "GIT_NO_LAZY_FETCH": true, "GIT_ALLOW_PROTOCOL": true,
					"GIT_NO_REPLACE_OBJECTS": true, "GIT_TERMINAL_PROMPT": true}
				for k := range env {
					if strings.HasPrefix(k, "GIT_") && !allowed[k] || k == "HATAORI_PROGRESS_HEAD_SECRET" || k == "HOME" {
						t.Errorf("git's environment has %s", k)
					}
				}
				for _, k := range []string{"GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL", "GIT_OPTIONAL_LOCKS", "GIT_NO_LAZY_FETCH", "GIT_TERMINAL_PROMPT"} {
					if _, ok := env[k]; !ok {
						t.Errorf("git's environment lacks %s", k)
					}
				}
				for _, k := range []string{"GIT_EXEC_PATH", "PATH"} {
					if v := env[k]; v != os.DevNull {
						t.Errorf("git's %s is %q, want %s", k, v, os.DevNull)
					}
				}
				if v, ok := env["GIT_ALLOW_PROTOCOL"]; !ok || v != "" {
					t.Errorf("git's GIT_ALLOW_PROTOCOL is %q, %v; want it empty", v, ok)
				}
				if got, want := env["GIT_DIR"], filepath.Join(dir, ".git"); got != want {
					t.Errorf("git's GIT_DIR is %q, want %q", got, want)
				}
			})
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
		{"symbolic-ref fails", `case "$*" in *show-ref*) exit 1 ;; esac; echo secret-in-workspace >&2; exit 128`, progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}},
		{"symbolic-ref prints garbage", `case "$*" in *show-ref*) exit 1 ;; esac; echo secret-in-workspace`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"quiet show-ref prints", `case "$*" in *--quiet*) echo secret-in-workspace ;; *show-ref*) echo 846d28a3f50a517bed6bee21758d1c2673946b41 ;; *) echo commit ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"config fails", `case "$*" in *" config "*) echo secret-in-workspace >&2; exit 128 ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}},
		{"config prints and finds nothing", `case "$*" in *" config "*) echo secret-in-workspace; exit 1 ;; *--quiet*) ;; *show-ref*) echo 846d28a3f50a517bed6bee21758d1c2673946b41 ;; *) echo commit ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"quiet show-ref prints and finds nothing", `case "$*" in *--quiet*) echo secret-in-workspace; exit 1 ;; *symbolic-ref*) echo refs/heads/main ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"config prints too much", `case "$*" in *" config "*) yes secret-in-workspace | head -c 100000 ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"symbolic-ref prints too much", `case "$*" in *show-ref*) exit 1 ;; esac; yes refs/heads/x | head -c 100000`, progressHead{State: progressHeadFailed, Reason: progressHeadMalformed}},
		{"cat-file prints garbage", `case "$*" in *--quiet*) ;; *show-ref*) echo 846d28a3f50a517bed6bee21758d1c2673946b41 ;; *) echo secret-in-workspace ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadNotCommit}},
		{"cat-file fails", `case "$*" in *--quiet*) ;; *show-ref*) echo 846d28a3f50a517bed6bee21758d1c2673946b41 ;; *) echo secret-in-workspace >&2; exit 128 ;; esac`, progressHead{State: progressHeadFailed, Reason: progressHeadGitFailed}},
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

// A file system that stops answering while the path is looked up holds the
// observation no longer than its time, or than the caller waits; a lookup
// that ends after the cancellation does not count. Each lookup is replaced
// before the observation that uses it starts.
func TestProgressHeadOfAPathThatStopsAnswering(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	old, oldTimeout := progressHeadLookup, progressHeadTimeout
	t.Cleanup(func() { progressHeadLookup, progressHeadTimeout = old, oldTimeout })
	progressHeadTimeout = 200 * time.Millisecond

	progressHeadLookup = func(string) progressHeadPath { <-release; return progressHeadPath{} }
	start := time.Now()
	wantProgressHead(t, observeProgressHead(context.Background(), t.TempDir()), progressHead{State: progressHeadFailed, Reason: progressHeadTimedOut})
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the read took %v", d)
	}

	progressHeadTimeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start = time.Now()
	wantProgressHead(t, observeProgressHead(ctx, t.TempDir()), progressHead{State: progressHeadFailed, Reason: progressHeadInterrupted})
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the read took %v", d)
	}

	// The path is gone, but the caller cancelled while it was looked up.
	ctx, cancel = context.WithCancel(context.Background())
	progressHeadLookup = func(string) progressHeadPath {
		cancel()
		return progressHeadPath{reason: progressHeadNoRepository}
	}
	wantProgressHead(t, observeProgressHead(ctx, t.TempDir()), progressHead{State: progressHeadFailed, Reason: progressHeadInterrupted})
}
