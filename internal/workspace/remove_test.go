package workspace

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// removal is an instance root with one workspace, a clone of a bare
// repository outside the root, all in the test's own temporary directory.
// The workspace starts clean and pushed: main with one commit, and a
// .gitignore that ignores *.log and cache/.
type removal struct {
	*repoFixture
	tmp  string
	root string
	r    Remover
}

func newRemoval(t *testing.T) *removal {
	t.Helper()
	return newRemovalIn(t, "root")
}

// newRemovalIn makes the instance root a directory of that name.
func newRemovalIn(t *testing.T, name string) *removal {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, name)
	f := &repoFixture{t: t, home: tmp, bare: filepath.Join(tmp, "remote", "repo.git"),
		clone: filepath.Join(root, Dir, "c", "s", "k")}
	work := filepath.Join(tmp, "work")
	for _, d := range []string{work, filepath.Dir(f.bare), filepath.Dir(f.clone)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.git(work, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(work, "a"), []byte("one\n"), 0o600)
	os.WriteFile(filepath.Join(work, ".gitignore"), []byte("*.log\ncache/\n"), 0o600)
	f.git(work, "add", "a", ".gitignore")
	f.git(work, "commit", "-q", "-m", "first")
	f.git(tmp, "clone", "-q", "--bare", work, f.bare)
	f.git(tmp, "clone", "-q", f.bare, f.clone)
	return &removal{repoFixture: f, tmp: tmp, root: root,
		r: Remover{Maker: Maker{Root: root, Environ: f.env}, Timeout: time.Minute}}
}

func (x *removal) check() error {
	return x.r.Check(context.Background(), x.clone)
}

// commit commits a new file in dir.
func (x *removal) commit(dir, name string) {
	x.t.Helper()
	x.commitAs(dir, name, name+"\n")
}

// commitAs commits a new file with a content in dir.
func (x *removal) commitAs(dir, name, content string) {
	x.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		x.t.Fatal(err)
	}
	x.git(dir, "add", name)
	x.git(dir, "commit", "-q", "-m", name)
}

// bareWithCommit makes another bare repository with one commit.
func (x *removal) bareWithCommit(name string) string {
	x.t.Helper()
	work := filepath.Join(x.tmp, name+"-work")
	os.MkdirAll(work, 0o700)
	x.git(work, "init", "-q", "-b", "main")
	x.commit(work, "s")
	bare := filepath.Join(x.tmp, "remote", name+".git")
	x.git(x.tmp, "clone", "-q", "--bare", work, bare)
	return bare
}

func wantRefusal(t *testing.T, err error, reason Reason, repo string) {
	t.Helper()
	var ref *Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("got %v, want a refusal for %q", err, reason)
	}
	if ref.Reason != reason || ref.Repo != repo {
		t.Fatalf("got %v (reason %q, repo %q), want reason %q in %q", err, ref.Reason, ref.Repo, reason, repo)
	}
	if !strings.Contains(err.Error(), string(reason)) {
		t.Fatalf("%v does not name the reason", err)
	}
}

func TestRemovableWhenCleanAndPushed(t *testing.T) {
	x := newRemoval(t)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

func TestRefuseModifiedFile(t *testing.T) {
	x := newRemoval(t)
	x.write("a", "changed\n")
	wantRefusal(t, x.check(), Modified, "")
}

func TestRefuseStagedFile(t *testing.T) {
	x := newRemoval(t)
	x.write("b", "new\n")
	x.git(x.clone, "add", "b")
	wantRefusal(t, x.check(), Staged, "")
}

func TestRefuseUntrackedFile(t *testing.T) {
	x := newRemoval(t)
	x.write("b", "new\n")
	wantRefusal(t, x.check(), Untracked, "")
}

func TestRefuseHiddenFile(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "update-index", "--assume-unchanged", "a")
	x.write("a", "changed\n")
	wantRefusal(t, x.check(), Hidden, "")
}

func TestRefuseIgnoredFileUnlessDisposable(t *testing.T) {
	x := newRemoval(t)
	x.write("build.log", "x\n")
	wantRefusal(t, x.check(), Ignored, "")
	x.r.Disposable = []string{"*.log"}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	// A pattern with a slash is read from the top of the repository.
	os.MkdirAll(filepath.Join(x.clone, "cache", "deep"), 0o700)
	x.write("cache/deep/f", "x\n")
	x.r.Disposable = []string{"*.log", "other/cache"}
	wantRefusal(t, x.check(), Ignored, "")
	x.r.Disposable = []string{"*.log", "cache/deep"}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

func TestRefuseLinkedWorktree(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "worktree", "add", "-q", "--detach", filepath.Join(x.tmp, "linked"))
	wantRefusal(t, x.check(), Worktree, "")
}

func TestRefuseUnpushedCommitOnBranch(t *testing.T) {
	x := newRemoval(t)
	x.commit(x.clone, "b")
	wantRefusal(t, x.check(), UnpushedRef, "")
}

func TestRefuseDetachedHEADWithUnpushedCommit(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "checkout", "-q", "--detach")
	x.commit(x.clone, "b")
	wantRefusal(t, x.check(), DetachedHEAD, "")
}

// With reflogs off, the detached HEAD is the only thing naming the commit
// (rev-list --all includes HEAD).
func TestRefuseDetachedHEADWithoutReflog(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "config", "core.logAllRefUpdates", "false")
	if err := os.RemoveAll(filepath.Join(x.clone, ".git", "logs")); err != nil {
		t.Fatal(err)
	}
	x.git(x.clone, "checkout", "-q", "--detach")
	x.commit(x.clone, "b")
	if _, err := os.Lstat(filepath.Join(x.clone, ".git", "logs", "HEAD")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("HEAD has a reflog: %v", err)
	}
	wantRefusal(t, x.check(), DetachedHEAD, "")
}

func TestRefuseStash(t *testing.T) {
	x := newRemoval(t)
	x.write("a", "changed\n")
	x.git(x.clone, "stash", "-q")
	wantRefusal(t, x.check(), Stash, "")
}

// autostashed makes the workspace hold uncommitted work that only an
// autostash of a stopped rebase, merge or checkout holds, and returns that commit. The
// tree is clean, and every commit a ref or reflog names is pushed.
func (x *removal) autostashed(kind string) string {
	x.t.Helper()
	x.git(x.clone, "branch", "-q", "other")
	x.commit(x.clone, "b")
	x.git(x.clone, "checkout", "-q", "other")
	x.commitAs(x.clone, "b", "another\n") // conflicts with main's
	x.git(x.clone, "checkout", "-q", "main")
	x.git(x.clone, "push", "-q", "origin", "main", "other")
	if err := x.check(); err != nil {
		x.t.Fatalf("clean and pushed: %v", err)
	}
	x.write("a", "work that is committed nowhere\n")
	// Those that stop exit with 1; what they leave is looked at below.
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = x.clone, x.env()
		out, err := cmd.CombinedOutput()
		x.t.Logf("git %v: %v\n%s", args, err, out)
	}
	switch kind {
	case "rebase-merge/autostash":
		run("rebase", "--autostash", "--exec", "false", "HEAD~1")
	case "rebase-apply/autostash":
		run("rebase", "--apply", "--autostash", "other")
		x.git(x.clone, "reset", "-q", "--hard") // the rebase goes on
	case "MERGE_AUTOSTASH":
		run("merge", "-s", "ours", "--no-commit", "--autostash", "other")
	case "CHECKOUT_AUTOSTASH_HEAD":
		// What checkout -m of git 2.56 leaves when it dies, as on a failing
		// required filter; git before it has no such autostash.
		x.git(x.clone, "update-ref", kind, x.git(x.clone, "stash", "create"))
		x.git(x.clone, "reset", "-q", "--hard")
	}
	b, err := os.ReadFile(filepath.Join(x.clone, ".git", filepath.FromSlash(kind)))
	if err != nil {
		x.t.Fatalf("no autostash: %v", err)
	}
	id := strings.TrimSpace(string(b))
	if got := x.git(x.clone, "status", "--porcelain", "--untracked-files=all"); got != "" {
		x.t.Fatalf("the tree is not clean:\n%s", got)
	}
	if got := x.git(x.clone, "stash", "list"); got != "" {
		x.t.Fatalf("the stash is not empty:\n%s", got)
	}
	if got := x.git(x.clone, "show", id+":a"); got != "work that is committed nowhere" {
		x.t.Fatalf("the autostash %s holds %q", id, got)
	}
	return id
}

func TestRefuseAutostash(t *testing.T) {
	for _, kind := range []string{"rebase-merge/autostash", "rebase-apply/autostash", "MERGE_AUTOSTASH", "CHECKOUT_AUTOSTASH_HEAD"} {
		t.Run(kind, func(t *testing.T) {
			x := newRemoval(t)
			id := x.autostashed(kind)
			err := x.check()
			wantRefusal(t, err, Stash, "")
			if d := err.(*Refusal).Detail; d != "commit "+id {
				t.Fatalf("the refusal names %q, want commit %s", d, id)
			}

			// A remote that has the commit is a place it exists.
			x.git(x.clone, "push", "-q", "origin", id+":refs/heads/wip")
			if err := x.check(); !strings.Contains(kind, "/") {
				if err != nil {
					t.Fatalf("the autostash is pushed: %v", err)
				}
			} else {
				wantRefusal(t, err, Stopped, "") // whatever it names
			}

			// What names no commit answers nothing.
			p := filepath.Join(x.clone, ".git", filepath.FromSlash(kind))
			tree := x.git(x.clone, "rev-parse", "HEAD^{tree}")
			for _, content := range []string{"", "HEAD\n", id[:20] + "\n", strings.Repeat("1", 40) + "\n", tree + "\n", id + "\n" + id + "\n"} {
				if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				wantRefusal(t, x.check(), GitError, "")
			}
			// Nor does what is no file of git's: a link that leads nowhere, or a
			// FIFO, which would hold up the one that reads it.
			os.Remove(p)
			if err := os.Symlink("gone", p); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), GitError, "")
			os.Remove(p)
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- x.check() }()
			select {
			case err := <-done:
				wantRefusal(t, err, GitError, "")
			case <-time.After(30 * time.Second):
				t.Fatalf("the check hangs at a FIFO at %s", kind)
			}

			// Nor does what cannot be looked at.
			if dir := filepath.Dir(p); strings.Contains(kind, "/") {
				os.RemoveAll(dir)
				if err := os.WriteFile(dir, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				wantRefusal(t, x.check(), Unreadable, "")
			}
		})
	}
}

// stops runs a git command that is to stop.
func (x *removal) stops(dir string, args ...string) {
	x.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, x.env()
	if out, err := cmd.CombinedOutput(); err == nil {
		x.t.Fatalf("git %v did not stop:\n%s", args, out)
	}
}

// onOrigin puts dir where its remote has everything that any of its refs,
// pseudo-refs and reflogs name, with no file changed, as a stop leaves it.
func (x *removal) onOrigin(dir string) {
	x.t.Helper()
	x.git(dir, "reset", "-q", "--hard", "origin/main")
	for _, ref := range []string{"ORIG_HEAD", "REBASE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "AUTO_MERGE"} {
		x.git(dir, "update-ref", "-d", ref)
	}
	x.git(dir, "reflog", "expire", "--expire=now", "--all")
	if got := x.git(dir, "status", "--porcelain"); got != "" {
		x.t.Fatalf("the tree is not clean:\n%s", got)
	}
}

// What a rebase, am, cherry-pick or revert keeps while it is stopped may be
// the only place that names a commit, or that has a patch at all.
func TestRefuseWhatIsStopped(t *testing.T) {
	for name, tc := range map[string]struct {
		keeps string
		stop  func(x *removal, dir string)
	}{
		"rebase": {"rebase-merge/orig-head", func(x *removal, dir string) {
			x.commit(dir, "b")
			x.stops(dir, "rebase", "--exec", "false", "--root", "--force-rebase")
		}},
		"rebase --apply": {"rebase-apply/orig-head", func(x *removal, dir string) {
			x.commit(dir, "b")
			x.git(dir, "checkout", "-q", "--detach", "origin/main")
			x.commitAs(dir, "b", "another\n")
			x.stops(dir, "rebase", "--apply", "main")
		}},
		"am": {"rebase-apply/0001", func(x *removal, dir string) {
			x.commitAs(dir, "f", "two\n")
			x.commitAs(dir, "f", "three\n")
			patch := filepath.Join(x.tmp, "patch")
			if err := os.WriteFile(patch, []byte(x.git(dir, "format-patch", "-1", "--stdout")+"\n"), 0o600); err != nil {
				x.t.Fatal(err)
			}
			x.git(dir, "reset", "-q", "--hard", "origin/main")
			x.stops(dir, "am", patch)
		}},
		"cherry-pick": {"sequencer/todo", func(x *removal, dir string) {
			x.git(dir, "checkout", "-q", "--detach")
			x.commitAs(dir, "f", "two\n")
			x.commitAs(dir, "f", "three\n")
			x.commitAs(dir, "f", "four\n")
			x.git(dir, "checkout", "-q", "main")
			x.stops(dir, "cherry-pick", "HEAD@{1}~1", "HEAD@{1}")
		}},
		"revert": {"sequencer/todo", func(x *removal, dir string) {
			x.commitAs(dir, "f", "two\n")
			x.commitAs(dir, "f", "three\n")
			x.commitAs(dir, "f", "four\n")
			x.stops(dir, "revert", "--no-edit", "HEAD~1", "HEAD~2")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			tc.stop(x, x.clone)
			x.git(x.clone, "checkout", "-q", "-f", "--detach", "origin/main")
			x.git(x.clone, "update-ref", "refs/heads/main", "origin/main") // git branch -f refuses while it is rebased
			x.onOrigin(x.clone)
			if _, err := os.Lstat(filepath.Join(x.clone, ".git", filepath.FromSlash(tc.keeps))); err != nil {
				t.Fatal(err)
			}
			err := x.check()
			wantRefusal(t, err, Stopped, "")
			if dir, _, _ := strings.Cut(tc.keeps, "/"); err.(*Refusal).Detail != dir {
				t.Fatalf("the refusal names %q", err.(*Refusal).Detail)
			}
			os.RemoveAll(filepath.Join(x.clone, ".git", filepath.Dir(tc.keeps)))
			if err := x.check(); err != nil {
				t.Fatalf("with nothing stopped: %v", err)
			}
		})
	}
	// Whatever is at the place of one, and whatever the repository.
	for _, at := range []string{"rebase-merge", "rebase-apply", "sequencer"} {
		t.Run("a link at "+at, func(t *testing.T) {
			x := newRemoval(t)
			if err := os.Symlink("gone", filepath.Join(x.clone, ".git", at)); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), Stopped, "")
		})
		for how, remove := range withoutCheckout {
			t.Run(at+" of a submodule after "+how, func(t *testing.T) {
				x := newRemoval(t)
				x.withSubmodule()
				remove(x)
				if err := os.Mkdir(filepath.Join(x.clone, ".git", "modules", "sub", at), 0o700); err != nil {
					t.Fatal(err)
				}
				wantRefusal(t, x.check(), Stopped, filepath.Join(".git", "modules", "sub"))
			})
		}
	}
}

// The git directory of a submodule is checked without its work tree too.
func TestRefuseAutostashOfASubmoduleWithoutCheckout(t *testing.T) {
	x := newRemoval(t)
	sub := x.bareWithCommit("sub")
	x.git(x.clone, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	x.commit(filepath.Join(x.clone, "sub"), "t")
	x.git(filepath.Join(x.clone, "sub"), "push", "-q")
	x.git(x.clone, "add", "sub")
	x.git(x.clone, "commit", "-q", "-m", "add sub")
	x.git(x.clone, "push", "-q")
	x.write("sub/s", "work that is committed nowhere\n")
	cmd := exec.Command("git", "rebase", "--autostash", "--exec", "false", "HEAD~1")
	cmd.Dir, cmd.Env = filepath.Join(x.clone, "sub"), x.env()
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the rebase did not stop:\n%s", out)
	}
	x.git(x.clone, "submodule", "deinit", "-q", "-f", "sub")
	wantRefusal(t, x.check(), Stash, filepath.Join(".git", "modules", "sub"))
}

// With its refs in a reftable, a repository has no file for a pseudo-ref; a
// file there is none of git's, and says nothing about the pseudo-ref.
func TestRefuseAutostashInAReftable(t *testing.T) {
	for _, ref := range []string{"MERGE_AUTOSTASH", "CHECKOUT_AUTOSTASH_HEAD"} {
		t.Run(ref, func(t *testing.T) {
			x := newRemoval(t)
			os.RemoveAll(x.clone)
			cmd := exec.Command("git", "clone", "-q", "--ref-format=reftable", x.bare, x.clone)
			cmd.Env = x.env()
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("this git makes no reftable: %.60s", out)
			}
			x.commit(x.clone, "b")
			x.git(x.clone, "push", "-q", "origin", "main")
			if err := x.check(); err != nil {
				t.Fatal(err)
			}
			x.git(x.clone, "branch", "-q", "other", "HEAD~1")
			x.git(x.clone, "checkout", "-q", "other")
			x.commit(x.clone, "c")
			x.git(x.clone, "push", "-q", "origin", "other")
			x.git(x.clone, "checkout", "-q", "main")
			x.write("a", "work that is committed nowhere\n")
			if ref == "MERGE_AUTOSTASH" {
				x.git(x.clone, "merge", "-q", "-s", "ours", "--no-commit", "--autostash", "other")
			} else {
				x.git(x.clone, "update-ref", ref, x.git(x.clone, "stash", "create"))
				x.git(x.clone, "reset", "-q", "--hard")
			}
			x.git(x.clone, "rev-parse", "--verify", ref)
			p := filepath.Join(x.clone, ".git", ref)
			if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s is a file: %v", ref, err)
			}
			wantRefusal(t, x.check(), Stash, "")
			if err := os.WriteFile(p, []byte(x.git(x.clone, "rev-parse", "HEAD")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), Stash, "")
		})
	}
}

func TestRefuseCommitOnlyInReflog(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "checkout", "-q", "-b", "gone")
	x.commit(x.clone, "b")
	x.git(x.clone, "checkout", "-q", "main")
	x.git(x.clone, "branch", "-q", "-D", "gone") // HEAD's reflog keeps it
	wantRefusal(t, x.check(), ReflogOnly, "")
}

// After a reset, ORIG_HEAD names the commit, also with reflogs off.
func TestRefuseCommitOnlyAtORIG_HEAD(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "config", "core.logAllRefUpdates", "false")
	if err := os.RemoveAll(filepath.Join(x.clone, ".git", "logs")); err != nil {
		t.Fatal(err)
	}
	x.commit(x.clone, "b")
	x.git(x.clone, "reset", "-q", "--hard", "HEAD~1")
	wantRefusal(t, x.check(), OtherRef, "")
}

// FETCH_HEAD names a commit on each of its lines, and any name at the top of
// the git directory may be a ref's.
func TestRefuseCommitOnlyAnotherPseudoRefNames(t *testing.T) {
	lone := func(x *removal) string {
		return x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
	}
	for name, make := range map[string]func(x *removal){
		"FETCH_HEAD": func(x *removal) {
			other := filepath.Join(x.tmp, "other")
			x.git(x.tmp, "clone", "-q", x.bare, other)
			x.commit(other, "n")
			x.git(x.clone, "fetch", "-q", other, "main")
			os.RemoveAll(other)
		},
		"a later line of FETCH_HEAD": func(x *removal) {
			other := filepath.Join(x.tmp, "other")
			x.git(x.tmp, "clone", "-q", x.bare, other)
			x.git(other, "checkout", "-q", "-b", "n")
			x.commit(other, "n")
			x.git(x.clone, "fetch", "-q", other, "main", "n")
			os.RemoveAll(other)
			if b, err := os.ReadFile(filepath.Join(x.clone, ".git", "FETCH_HEAD")); err != nil || strings.Count(string(b), "\n") != 2 {
				x.t.Fatalf("%s %v", b, err)
			}
		},
		"a tag in FETCH_HEAD": func(x *removal) {
			other := filepath.Join(x.tmp, "other")
			x.git(x.tmp, "clone", "-q", x.bare, other)
			x.commit(other, "n")
			x.git(other, "tag", "-a", "-m", "n", "n")
			x.git(x.clone, "fetch", "-q", "--no-tags", other, "tag", "n")
			x.git(x.clone, "update-ref", "-d", "refs/tags/n")
			os.RemoveAll(other)
		},
		"BISECT_HEAD": func(x *removal) {
			x.git(x.clone, "config", "core.logAllRefUpdates", "false")
			x.git(x.clone, "update-ref", "BISECT_HEAD", lone(x))
		},
		"a name git does not use": func(x *removal) {
			x.git(x.clone, "config", "core.logAllRefUpdates", "false")
			x.git(x.clone, "update-ref", "MY_WORK", lone(x))
		},
		"a link": func(x *removal) {
			p := filepath.Join(x.tmp, "elsewhere")
			if err := os.WriteFile(p, []byte(lone(x)+"\n"), 0o600); err != nil {
				x.t.Fatal(err)
			}
			if err := os.Symlink(p, filepath.Join(x.clone, ".git", "MY_WORK")); err != nil {
				x.t.Fatal(err)
			}
		},
		"after a long line, with no newline": func(x *removal) {
			b := strings.Repeat("x", 10000) + "\n" + lone(x)
			if err := os.WriteFile(filepath.Join(x.clone, ".git", "MY_WORK"), []byte(b), 0o600); err != nil {
				x.t.Fatal(err)
			}
		},
		"in upper case": func(x *removal) {
			b := strings.ToUpper(lone(x)) + "\n"
			if err := os.WriteFile(filepath.Join(x.clone, ".git", "MY_WORK"), []byte(b), 0o600); err != nil {
				x.t.Fatal(err)
			}
		},
		"a file that cannot be read": func(x *removal) {
			if os.Geteuid() == 0 {
				x.t.Skip("root reads every file")
			}
			if err := os.WriteFile(filepath.Join(x.clone, ".git", "MY_WORK"), nil, 0); err != nil {
				x.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			make(x)
			reason := OtherRef
			if name == "a file that cannot be read" {
				reason = Unreadable
			}
			wantRefusal(t, x.check(), reason, "")
		})
	}
}

func TestRefuseCommitOnlyAPseudoRefOfASHA256RepositoryNames(t *testing.T) {
	x := newRemoval(t)
	dir := filepath.Join(x.clone, ".git", "n")
	x.git(x.tmp, "init", "-q", "--bare", "--object-format=sha256", dir)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	x.git(dir, "update-ref", "MY_WORK", x.git(dir, "commit-tree", "-m", "w", x.git(dir, "mktree")))
	wantRefusal(t, x.check(), OtherRef, filepath.Join(".git", "n"))
}

func TestRefuseCommitOnlyAPseudoRefInAReftableNames(t *testing.T) {
	x := newRemoval(t)
	cmd := exec.Command("git", "refs", "migrate", "--ref-format=reftable")
	cmd.Dir, cmd.Env = x.clone, x.env()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git has no reftable: %s", out)
	}
	x.git(x.clone, "config", "core.logAllRefUpdates", "false")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	x.git(x.clone, "update-ref", "BISECT_HEAD", x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}"))
	wantRefusal(t, x.check(), OtherRef, "")
}

// git lists no ref that is outside refs/, unless it is one of a few names, and
// writes no reflog for it; each of these is one it makes and reads.
func TestRefuseCommitOnlyARefOutsideRefsNames(t *testing.T) {
	for _, ref := range []string{"heads/foo", "a/b/c/d", "objects/foo", "objects/pack/foo", "logs/foo", "hooks/foo"} {
		t.Run(ref, func(t *testing.T) {
			x := newRemoval(t)
			pushed := x.git(x.clone, "rev-parse", "HEAD")
			x.git(x.clone, "config", "core.logAllRefUpdates", "false")
			x.git(x.clone, "update-ref", ref, pushed)
			if err := x.check(); err != nil {
				t.Fatal(err)
			}
			work := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
			x.git(x.clone, "update-ref", ref, work)
			if got := x.git(x.clone, "rev-parse", "--verify", ref); got != work {
				t.Fatalf("%s is %s, want %s", ref, got, work)
			}
			wantRefusal(t, x.check(), OtherRef, "")
		})
	}
	t.Run("tag object", func(t *testing.T) {
		x := newRemoval(t)
		x.git(x.clone, "tag", "-a", "-m", "n", "n")
		x.git(x.clone, "update-ref", "tags/n", x.git(x.clone, "rev-parse", "n"))
		x.git(x.clone, "tag", "-d", "n")
		wantRefusal(t, x.check(), OtherObject, "")
	})
	t.Run("packed", func(t *testing.T) {
		x := newRemoval(t)
		work := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
		// What was packed of a ref that is in a file now is no ref.
		x.git(x.clone, "update-ref", "refs/heads/old", x.git(x.clone, "commit-tree", "-m", "old", "HEAD^{tree}"))
		x.git(x.clone, "pack-refs", "--all")
		x.git(x.clone, "update-ref", "refs/heads/old", "HEAD")
		x.git(x.clone, "reflog", "expire", "--expire=now", "--all")
		if err := x.check(); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(x.clone, ".git", "packed-refs")
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		head, refs, _ := strings.Cut(string(b), "\n")
		if err := os.WriteFile(p, []byte(head+"\n"+work+" heads/foo\n"+refs), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := x.git(x.clone, "rev-parse", "--verify", "heads/foo"); got != work {
			t.Fatalf("heads/foo is %s, want %s", got, work)
		}
		wantRefusal(t, x.check(), OtherRef, "")
	})
	// Refs of its own that git does not list, as it lists those of the common
	// directory, may have names that no ref outside refs/ has.
	t.Run("common directory", func(t *testing.T) {
		x := newRemoval(t)
		dir := filepath.Join(x.clone, ".git")
		common := filepath.Join(dir, "common")
		work := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
		if err := os.Mkdir(common, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"objects", "refs", "config", "packed-refs"} {
			if err := os.Rename(filepath.Join(dir, name), filepath.Join(common, name)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "commondir"), []byte("common\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := x.git(x.clone, "rev-parse", "--git-path", "objects"); !strings.HasSuffix(got, "common/objects") {
			t.Fatal(got)
		}
		if err := os.WriteFile(filepath.Join(dir, "packed-refs"), []byte("# pack-refs with: peeled fully-peeled sorted \n"+work+" refs/heads/private\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		wantRefusal(t, x.check(), Worktree, "")
	})
	// A table that is listed and then is not there, as when git has just put
	// it in another.
	t.Run("table that is gone", func(t *testing.T) {
		x := newRemoval(t)
		dir := filepath.Join(x.clone, ".git", "reftable")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := x.check(); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("nothing", filepath.Join(dir, "a.ref")); err != nil {
			t.Fatal(err)
		}
		wantRefusal(t, x.check(), Unreadable, "")
	})
	// git's list of refs for dumb clients, which is as old as the last gc.
	t.Run("info/refs", func(t *testing.T) {
		x := newRemoval(t)
		old := x.git(x.clone, "commit-tree", "-m", "old", "HEAD^{tree}")
		x.git(x.clone, "update-ref", "refs/a", old)
		x.git(x.clone, "update-server-info")
		x.git(x.clone, "update-ref", "-d", "refs/a")
		b, err := os.ReadFile(filepath.Join(x.clone, ".git", "info", "refs"))
		if err != nil || !bytes.HasPrefix(b, []byte(old)) {
			t.Fatalf("info/refs is %q, %v", b, err)
		}
		if err := x.check(); err != nil {
			t.Fatal(err)
		}
		// With that id git finds the ref as it should be, and writes nothing.
		x.git(x.clone, "update-ref", "info/refs", x.git(x.clone, "commit-tree", "-m", "work", "HEAD^{tree}"))
		wantRefusal(t, x.check(), OtherRef, "")
	})
	t.Run("behind a link", func(t *testing.T) {
		x := newRemoval(t)
		away := filepath.Join(x.tmp, "away")
		if err := os.Mkdir(away, 0o700); err != nil {
			t.Fatal(err)
		}
		// It may lead back, too.
		if err := os.Symlink(filepath.Join(x.clone, ".git"), filepath.Join(away, "back")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(away, filepath.Join(x.clone, ".git", "heads")); err != nil {
			t.Fatal(err)
		}
		if err := x.check(); err != nil {
			t.Fatal(err)
		}
		x.git(x.clone, "update-ref", "heads/foo", x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}"))
		wantRefusal(t, x.check(), OtherRef, "")
		for i := range 10001 {
			if err := os.WriteFile(filepath.Join(away, strconv.Itoa(i)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		os.Remove(filepath.Join(away, "foo"))
		wantRefusal(t, x.check(), Unreadable, "")
	})
}

func TestRefuseCommitOnlyARefOutsideRefsInAReftableNames(t *testing.T) {
	for _, ref := range []string{"MY_WORK", "heads/foo", "BISECT_HEAD"} {
		for _, format := range []string{"sha1", "sha256"} {
			t.Run(ref+" "+format, func(t *testing.T) {
				x := newRemoval(t)
				os.RemoveAll(x.clone)
				cmd := exec.Command("git", "init", "-q", "--ref-format=reftable", "--object-format="+format, x.clone)
				cmd.Env = x.env()
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Skipf("this git makes no reftable: %.60s", out)
				}
				x.git(x.clone, "config", "core.logAllRefUpdates", "false")
				if format == "sha1" {
					x.git(x.clone, "remote", "add", "origin", x.bare)
					x.git(x.clone, "fetch", "-q", "origin")
					x.git(x.clone, "update-ref", ref, "origin/main")
				}
				if err := x.check(); err != nil {
					t.Fatal(err)
				}
				work := x.git(x.clone, "commit-tree", "-m", "w", x.git(x.clone, "mktree"))
				x.git(x.clone, "update-ref", ref, work)
				if got := x.git(x.clone, "rev-parse", "--verify", ref); got != work {
					t.Fatalf("%s is %s, want %s", ref, got, work)
				}
				wantRefusal(t, x.check(), OtherRef, "")

				// A pack that git cannot read it leaves out of its list.
				p := x.pack(work) + ".idx"
				os.Chmod(p, 0o600)
				if err := os.WriteFile(p, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				wantRefusal(t, x.check(), GitError, "")
			})
		}
	}
}

// Where the refs are at another place, only git knows which there are.
func TestRefuseRefsElsewhere(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "update-ref", "heads/foo", x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}"))
	refs := filepath.Join(x.tmp, "refs")
	if err := os.Mkdir(refs, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HEAD", "refs", "heads", "packed-refs"} {
		if out, err := exec.Command("cp", "-R", filepath.Join(x.clone, ".git", name), refs).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	os.RemoveAll(filepath.Join(x.clone, ".git", "heads"))
	x.git(x.clone, "config", "core.repositoryFormatVersion", "1")
	x.git(x.clone, "config", "extensions.refStorage", "files://"+refs)
	err := x.check()
	cmd := exec.Command("git", "-C", x.clone, "rev-parse", "--verify", "heads/foo")
	cmd.Env = x.env()
	if cmd.Run() == nil {
		wantRefusal(t, err, Unreadable, "")
	} else if err == nil { // this git knows no such place
		t.Fatal("not refused")
	}
}

// onlyInAReflog makes a commit that only a reflog of the clone names, in a
// pack of its own unless it is to be loose. It returns the pack's or the
// object's file.
func onlyInAReflog(x *removal, loose bool) string {
	x.t.Helper()
	x.git(x.clone, "gc", "-q")
	packs := func() []string {
		p, _ := filepath.Glob(filepath.Join(x.clone, ".git/objects/pack/*.pack"))
		return p
	}
	have := packs()
	x.commit(x.clone, "n")
	id := x.git(x.clone, "rev-parse", "HEAD")
	x.git(x.clone, "reset", "-q", "--hard", "HEAD~1")
	os.Remove(filepath.Join(x.clone, ".git/ORIG_HEAD"))
	if loose {
		return filepath.Join(x.clone, ".git/objects", id[:2], id[2:])
	}
	x.git(x.clone, "repack", "-q", "-d")
	for _, p := range packs() {
		if !slices.Contains(have, p) {
			return p
		}
	}
	x.t.Fatal("no new pack")
	return ""
}

// git takes what it cannot open for missing, and leaves out a commit that only
// a reflog names.
func TestRefuseReflogOfWhatCannotBeRead(t *testing.T) {
	asRoot := os.Getuid() == 0
	linked := func(t *testing.T, x *removal) string {
		pack := onlyInAReflog(x, false)
		dir, away := filepath.Dir(pack), filepath.Join(x.tmp, "packs")
		if err := os.Rename(dir, away); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(away, dir); err != nil {
			t.Fatal(err)
		}
		return pack
	}
	for name, lose := range map[string]func(t *testing.T, x *removal){
		"index": func(t *testing.T, x *removal) {
			os.Chmod(strings.TrimSuffix(onlyInAReflog(x, false), ".pack")+".idx", 0)
		},
		"pack": func(t *testing.T, x *removal) {
			os.Chmod(onlyInAReflog(x, false), 0)
		},
		"loose": func(t *testing.T, x *removal) {
			os.Chmod(onlyInAReflog(x, true), 0)
		},
		"no index": func(t *testing.T, x *removal) {
			os.Remove(strings.TrimSuffix(onlyInAReflog(x, false), ".pack") + ".idx")
		},
		"index that is no file": func(t *testing.T, x *removal) {
			idx := strings.TrimSuffix(onlyInAReflog(x, false), ".pack") + ".idx"
			os.Remove(idx)
			l, err := net.Listen("unix", filepath.Join(x.tmp, "l"))
			if err != nil {
				t.Skip(err) // a path too long for a socket
			}
			l.(*net.UnixListener).SetUnlinkOnClose(false)
			l.Close()
			if err := os.Rename(filepath.Join(x.tmp, "l"), idx); err != nil {
				t.Fatal(err)
			}
		},
		// On a disk that is not mounted, perhaps.
		"alternate that is gone": func(t *testing.T, x *removal) {
			if err := os.WriteFile(filepath.Join(x.clone, ".git", "objects", "info", "alternates"), []byte(filepath.Join(x.tmp, "gone")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"alternates that are a link to nothing": func(t *testing.T, x *removal) {
			if err := os.Symlink("nothing", filepath.Join(x.clone, ".git", "objects", "info", "alternates")); err != nil {
				t.Fatal(err)
			}
		},
		"alternates that are no file": func(t *testing.T, x *removal) {
			if err := os.Mkdir(filepath.Join(x.clone, ".git", "objects", "info", "alternates"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"cut index": func(t *testing.T, x *removal) {
			idx := strings.TrimSuffix(onlyInAReflog(x, false), ".pack") + ".idx"
			os.Chmod(idx, 0o600)
			if err := os.Truncate(idx, 100); err != nil {
				t.Fatal(err)
			}
		},
		"pack behind a link": func(t *testing.T, x *removal) {
			os.Chmod(strings.TrimSuffix(linked(t, x), ".pack")+".idx", 0)
		},
		"no index behind a link": func(t *testing.T, x *removal) {
			os.Remove(strings.TrimSuffix(linked(t, x), ".pack") + ".idx")
		},
		"pack that is a link to nothing": func(t *testing.T, x *removal) {
			pack := onlyInAReflog(x, false)
			os.Remove(pack)
			if err := os.Symlink("nothing", pack); err != nil {
				t.Fatal(err)
			}
		},
		"alternate": func(t *testing.T, x *removal) {
			pack := strings.TrimSuffix(onlyInAReflog(x, false), ".pack")
			// Two on the way, the second relative.
			objects := filepath.Join(x.clone, ".git", "objects")
			one, two := filepath.Join(x.clone, ".git", "one"), filepath.Join(x.tmp, "two")
			for _, dir := range []string{filepath.Join(one, "info"), filepath.Join(two, "pack")} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for dir, to := range map[string]string{objects: "../one\n", one: "\"" + two + "\"\n"} {
				if err := os.WriteFile(filepath.Join(dir, "info", "alternates"), []byte(to), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, ext := range []string{".pack", ".idx"} {
				if err := os.Rename(pack+ext, filepath.Join(two, "pack", filepath.Base(pack)+ext)); err != nil {
					t.Fatal(err)
				}
			}
			os.Remove(pack + ".rev")
			wantRefusal(t, x.check(), ReflogOnly, "")
			os.Chmod(filepath.Join(two, "pack", filepath.Base(pack)+".idx"), 0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if asRoot && slices.Contains([]string{"index", "pack", "loose", "pack behind a link", "alternate"}, name) {
				t.Skip("root opens everything")
			}
			x := newRemoval(t)
			lose(t, x)
			reason := Unreadable
			if name == "cut index" || name == "alternate that is gone" {
				reason = GitError
			}
			wantRefusal(t, x.check(), reason, "")
		})
	}
}

// git 2.43 leaves out the whole reflog of a ref whose value no ref may have.
func TestRefuseReflogOfARefThatIsBad(t *testing.T) {
	for _, like := range []bool{false, true} {
		t.Run(fmt.Sprintf("like a git directory=%v", like), func(t *testing.T) {
			x := newRemoval(t)
			x.git(x.clone, "checkout", "-q", "-b", "y")
			x.commit(x.clone, "y")
			x.git(x.clone, "checkout", "-q", "main")
			os.Remove(filepath.Join(x.clone, ".git", "logs", "HEAD"))
			heads := filepath.Join(x.clone, ".git", "logs", "refs", "heads")
			if like { // the reflogs of branches HEAD and objects/x
				x.write(".git/logs/refs/heads/HEAD", "")
				if err := os.Mkdir(filepath.Join(heads, "objects"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(x.clone, ".git", "refs", "heads", "y"), []byte("ref: refs/heads/a..b\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := x.check(); err == nil {
				t.Fatal("no refusal")
			}
		})
	}
}

// git reads no alternates there.
func TestCheckDoesNotWaitForAlternatesOfPacks(t *testing.T) {
	x := newRemoval(t)
	dir := filepath.Join(x.clone, ".git", "objects", "pack", "info")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "alternates"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// What was pruned, and what git left on the way, is nothing to lose.
func TestRemovableWithReflogOfPruned(t *testing.T) {
	x := newRemoval(t)
	pack := onlyInAReflog(x, false)
	os.Remove(pack)
	for _, ext := range []string{".idx", ".rev"} {
		os.Remove(strings.TrimSuffix(pack, ".pack") + ext)
	}
	for _, name := range []string{"tmp_pack_a1b2c3", "tmp_idx_a1b2c3", ".tmp-12-pack-" + strings.Repeat("1", 40) + ".pack"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(pack), name), []byte("PACK"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// A fetch from the remote, and what is gone already, are nothing to lose.
func TestRemovableWithPseudoRefs(t *testing.T) {
	x := newRemoval(t)
	other := filepath.Join(x.tmp, "other")
	x.git(x.tmp, "clone", "-q", x.bare, other)
	x.git(other, "checkout", "-q", "-b", "n")
	x.commit(other, "n")
	x.git(other, "tag", "-a", "-m", "n", "n")
	x.git(other, "push", "-q", "origin", "refs/heads/n", "refs/tags/n")
	x.git(x.clone, "fetch", "-q", "--tags", "origin")
	if err := os.Symlink("nothing", filepath.Join(x.clone, ".git", "MY_LINK")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"MY_FIFO", "heads/FIFO", "reftable/FIFO"} {
		p = filepath.Join(x.clone, ".git", p)
		os.Mkdir(filepath.Dir(p), 0o700)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	// Where the history was cut is no name.
	shallow := filepath.Join(x.clone, ".git", "shallow")
	if err := os.WriteFile(shallow, []byte(x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	os.Remove(shallow)
	// Pruned, and not one of this repository's ids.
	gone := strings.Repeat("1", 40) + "\tbranch 'n' of elsewhere\n" + strings.Repeat("2", 64) + "\n"
	if err := os.WriteFile(filepath.Join(x.clone, ".git", "FETCH_HEAD"), []byte(gone), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// pack moves an object of the clone to a pack of its own, and returns the
// pack's path without a suffix.
func (x *removal) pack(id string) string {
	x.t.Helper()
	cmd := exec.Command("git", "pack-objects", "-q", ".git/objects/pack/pack")
	cmd.Dir, cmd.Env, cmd.Stdin = x.clone, x.env(), strings.NewReader(id+"\n")
	out, err := cmd.Output()
	if err != nil {
		x.t.Fatal(err)
	}
	objects := filepath.Join(x.clone, ".git", "objects")
	os.Remove(filepath.Join(objects, id[:2], id[2:]))
	return filepath.Join(objects, "pack", "pack-"+strings.TrimSpace(string(out)))
}

// git says the same of an object it cannot read as of one that is gone.
func TestRefusePseudoRefWithAnObjectThatCannotBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		suffix string
		breaks func(p string) error
		want   Reason
	}{
		"a loose object":       {"", func(p string) error { return os.WriteFile(p, []byte("junk\n"), 0o600) }, GitError},
		"an index of no index": {".idx", func(p string) error { return os.WriteFile(p, []byte("junk\n"), 0o600) }, GitError},
		"a pack of mode 000":   {".pack", func(p string) error { return os.Chmod(p, 0) }, Unreadable},
		"an index of mode 000": {".idx", func(p string) error { return os.Chmod(p, 0) }, Unreadable},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.want == Unreadable && os.Geteuid() == 0 {
				t.Skip("root reads every file")
			}
			x := newRemoval(t)
			id := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
			p := filepath.Join(x.clone, ".git", "objects", id[:2], id[2:])
			if tc.suffix != "" {
				p = x.pack(id) + tc.suffix
			}
			if err := os.WriteFile(filepath.Join(x.clone, ".git", "FETCH_HEAD"), []byte(id+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), OtherRef, "")
			os.Chmod(p, 0o600)
			if err := tc.breaks(p); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), tc.want, "")
		})
	}
}

// A ref names more than commits.
func TestRefuseRefToWhatIsNoCommit(t *testing.T) {
	tree := func(x *removal) string {
		x.write("a", "work\n")
		x.git(x.clone, "add", "a")
		defer x.git(x.clone, "reset", "-q", "--hard")
		return x.git(x.clone, "write-tree")
	}
	blob := func(x *removal) string {
		p := filepath.Join(x.tmp, "blob")
		if err := os.WriteFile(p, []byte("work\n"), 0o600); err != nil {
			x.t.Fatal(err)
		}
		return x.git(x.clone, "hash-object", "-w", p)
	}
	for name, tc := range map[string]struct {
		kind string
		make func(x *removal)
	}{
		"annotated tag": {"tag", func(x *removal) { x.git(x.clone, "tag", "-a", "-m", "notes written here", "v1") }},
		"tag of a tag": {"tag", func(x *removal) {
			x.git(x.clone, "tag", "-a", "-m", "pushed", "v1")
			x.git(x.clone, "push", "-q", "origin", "v1")
			x.git(x.clone, "tag", "-a", "-m", "notes written here", "v2", "v1")
		}},
		"tag of a tree": {"tree", func(x *removal) { x.git(x.clone, "tag", "t", tree(x)) }},
		"tag of a blob": {"blob", func(x *removal) { x.git(x.clone, "tag", "t", blob(x)) }},
		"annotated tag of a tree": {"tag", func(x *removal) {
			x.git(x.clone, "tag", "-a", "-m", "t", "t", tree(x))
		}},
		"ref outside refs/tags": {"tree", func(x *removal) { x.git(x.clone, "update-ref", "refs/work", tree(x)) }},
		"tag in FETCH_HEAD": {"tag", func(x *removal) {
			x.git(x.clone, "tag", "-a", "-m", "notes written here", "v1")
			x.git(x.clone, "fetch", "-q", ".", "tag", "v1")
			x.git(x.clone, "tag", "-d", "v1")
		}},
		"tag that only a reflog names": {"tag", func(x *removal) {
			x.git(x.clone, "config", "core.logAllRefUpdates", "always")
			x.git(x.clone, "tag", "-a", "-m", "notes written here", "v1")
			x.git(x.clone, "tag", "-f", "v1", "HEAD")
		}},
		"tag moved since it was pushed": {"tag", func(x *removal) {
			x.git(x.clone, "tag", "-a", "-m", "pushed", "v1")
			x.git(x.clone, "push", "-q", "origin", "v1")
			x.git(x.clone, "tag", "-f", "-a", "-m", "notes written here", "v1")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			tc.make(x)
			err := x.check()
			wantRefusal(t, err, OtherObject, "")
			if d := err.(*Refusal).Detail; !strings.HasPrefix(d, tc.kind+" ") {
				t.Fatal(d)
			}
		})
	}
}

func TestRemovableWithTagsTheRemoteHas(t *testing.T) {
	x := newRemoval(t)
	p := filepath.Join(x.tmp, "blob")
	if err := os.WriteFile(p, []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.git(x.clone, "tag", "light")
	x.git(x.clone, "tag", "-a", "-m", "m", "v1")
	x.git(x.clone, "tag", "-a", "-m", "m", "v2", "v1")
	x.git(x.clone, "tag", "tree", "HEAD^{tree}")
	x.git(x.clone, "tag", "blob", x.git(x.clone, "hash-object", "-w", p))
	x.git(x.clone, "push", "-q", "--tags", "origin")
	// The remote has the tag by another name, or within another tag.
	x.git(x.clone, "tag", "alias", "v1")
	x.git(x.clone, "push", "-q", "origin", ":refs/tags/v1")
	x.git(x.clone, "fetch", "-q", "--tags", "origin")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// A tree or blob of a commit that the remote has, however old.
func TestRemovableWithTreesAndBlobsOfCommitsTheRemoteHas(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "checkout", "-q", "-b", "side")
	x.commit(x.clone, "s")
	x.git(x.clone, "checkout", "-q", "main")
	x.commit(x.clone, "m")
	x.git(x.clone, "cherry-pick", "side")
	if _, err := os.Stat(filepath.Join(x.clone, ".git", "AUTO_MERGE")); err != nil {
		t.Log("this git leaves no AUTO_MERGE")
	}
	x.git(x.clone, "branch", "-q", "-D", "side")
	x.git(x.clone, "tag", "t", "HEAD~1^{tree}")
	x.git(x.clone, "tag", "b", "HEAD:m")
	for _, name := range []string{"n", "o"} {
		x.commit(x.clone, name)
	}
	x.git(x.clone, "rm", "-q", "m")
	x.git(x.clone, "commit", "-q", "-m", "rm")
	x.git(x.clone, "push", "-q", "origin", "main")
	x.git(x.clone, "reflog", "expire", "--expire=now", "--all")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	// The remote is ahead of the clone.
	other := filepath.Join(x.tmp, "other")
	x.git(x.tmp, "clone", "-q", x.bare, other)
	x.commit(other, "p")
	x.git(other, "push", "-q", "origin", "main")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(x.tmp, "blob")
	if err := os.WriteFile(blob, []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := x.git(x.clone, "hash-object", "-w", blob)
	x.git(x.clone, "tag", "w", id)
	wantRefusal(t, x.check(), OtherObject, "")
	if d := x.check().(*Refusal).Detail; d != "blob "+id {
		t.Fatal(d)
	}
}

func TestRefuseRefToABlobInARepositoryWithNoCommit(t *testing.T) {
	x := newRemoval(t)
	dir := filepath.Join(x.clone, ".git", "n")
	x.git(x.tmp, "init", "-q", "--bare", "-b", "main", dir)
	blob := filepath.Join(x.tmp, "blob")
	if err := os.WriteFile(blob, []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.git(dir, "tag", "w", x.git(dir, "hash-object", "-w", blob))
	wantRefusal(t, x.check(), OtherObject, filepath.Join(".git", "n"))
}

// What is on a remote that does not count is on none.
func TestRefuseTagOnARemoteThatDoesNotCount(t *testing.T) {
	x := newRemoval(t)
	other := filepath.Join(x.root, Dir, "c", "s", "other")
	x.git(x.tmp, "clone", "-q", "--bare", x.bare, other)
	x.git(x.clone, "remote", "add", "other", other)
	x.git(x.clone, "tag", "-a", "-m", "m", "v1")
	x.git(x.clone, "push", "-q", "other", "v1")
	wantRefusal(t, x.check(), RemoteIsLocal, "")
}

// The remote-tracking ref says the commit is pushed; the remote no longer
// has it.
func TestRefuseCommitTheRemoteNoLongerHas(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "checkout", "-q", "-b", "feature")
	x.commit(x.clone, "b")
	x.git(x.clone, "push", "-q", "origin", "feature")
	x.git(x.clone, "checkout", "-q", "main")
	x.git(x.clone, "branch", "-q", "-D", "feature")
	x.git(x.bare, "branch", "-q", "-D", "feature")
	if st := x.mustState(); st.Unpushed != 0 {
		t.Fatalf("the last fetch should say pushed: %+v", st)
	}
	wantRefusal(t, x.check(), RemoteGone, "")
}

func TestRefuseSubmoduleWithUnpushedCommit(t *testing.T) {
	x := newRemoval(t)
	sub := x.bareWithCommit("sub")
	x.git(x.clone, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	x.git(x.clone, "commit", "-q", "-m", "add sub")
	x.git(x.clone, "push", "-q")
	if err := x.check(); err != nil {
		t.Fatalf("pushed submodule: %v", err)
	}
	x.commit(filepath.Join(x.clone, "sub"), "t")
	x.git(x.clone, "add", "sub")
	x.git(x.clone, "commit", "-q", "-m", "move sub")
	x.git(x.clone, "push", "-q")
	wantRefusal(t, x.check(), UnpushedRef, "sub")
}

func TestRefuseSubmoduleWithoutCheckout(t *testing.T) {
	x := newRemoval(t)
	sub := x.bareWithCommit("sub")
	x.git(x.clone, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	x.commit(filepath.Join(x.clone, "sub"), "t")
	x.git(x.clone, "add", "sub")
	x.git(x.clone, "commit", "-q", "-m", "add sub")
	x.git(x.clone, "push", "-q")
	x.git(x.clone, "submodule", "deinit", "-q", "-f", "sub")
	if _, err := os.Lstat(filepath.Join(x.clone, "sub", ".git")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("sub is still checked out: %v", err)
	}
	wantRefusal(t, x.check(), UnpushedRef, filepath.Join(".git", "modules", "sub"))
}

// withSubmodule adds a submodule at sub, with everything pushed, and returns
// its directory.
func (x *removal) withSubmodule() string {
	x.t.Helper()
	sub := x.bareWithCommit("sub")
	x.git(x.clone, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	x.git(x.clone, "commit", "-q", "-m", "add sub")
	x.git(x.clone, "push", "-q")
	if err := x.check(); err != nil {
		x.t.Fatalf("pushed submodule: %v", err)
	}
	return filepath.Join(x.clone, "sub")
}

// With core.ignorecase, git takes these for what is tracked, or for a .git.
func TestRefuseUntrackedFileThatDiffersInCase(t *testing.T) {
	x := newRemoval(t)
	x.withSubmodule()
	x.r.Disposable = []string{"cache"}
	x.write(".gitignore", "cache\n")
	os.MkdirAll(filepath.Join(x.clone, "d"), 0o700)
	x.write("d/f", "x\n")
	x.write("d/CACHE", "tracked\n")
	x.git(x.clone, "add", "-f", ".")
	x.git(x.clone, "commit", "-q", "-m", "more")
	x.git(x.clone, "push", "-q")
	x.write("cache", "x\n")
	_, err := os.Lstat(filepath.Join(x.clone, "D"))
	folds := err == nil
	x.git(x.clone, "config", "core.ignorecase", "true")
	if err := x.check(); err != nil {
		t.Fatalf("clean and pushed: %v", err)
	}
	if folds {
		// git finds each under its own name.
		for _, p := range []string{"a", "d"} {
			p = filepath.Join(x.clone, p)
			for _, to := range []string{p + "x", filepath.Join(x.clone, strings.ToUpper(filepath.Base(p)))} {
				if err := os.Rename(p, to); err != nil {
					t.Fatal(err)
				}
				p = to
			}
			if err := x.check(); err != nil {
				t.Fatalf("clean, pushed and renamed to %s: %v", p, err)
			}
		}
		return
	}
	for _, tc := range []struct{ p, at string }{
		{"A", "A"}, {"D/f", "D/f"}, {"d/F", "d/F"}, {"d/.GIT/notes", "d/.GIT/notes"}, {".GIT", ".GIT"}, {"SUB/notes.txt", "SUB/notes.txt"},
		{"d/Cache", "d/Cache"}, {"sub/.Git/notes", ".Git/notes"},
	} {
		t.Run(tc.p, func(t *testing.T) {
			os.MkdirAll(filepath.Dir(filepath.Join(x.clone, tc.p)), 0o700)
			x.write(tc.p, "work that is committed nowhere\n")
			defer os.RemoveAll(filepath.Join(x.clone, tc.p))
			repo := ""
			if strings.HasPrefix(tc.p, "sub/") {
				repo = "sub"
				x.git(filepath.Join(x.clone, "sub"), "config", "core.ignorecase", "true")
			}
			err := x.check()
			wantRefusal(t, err, Untracked, repo)
			if err.(*Refusal).Detail != tc.at {
				t.Fatalf("the refusal names %q", err.(*Refusal).Detail)
			}
		})
	}
}

// withoutCheckout are the ways git removes the checkout of the submodule at
// sub and keeps its git directory. After git rm, core.worktree names a
// directory that is gone, and git runs nothing there; after the others it is
// not set.
var withoutCheckout = map[string]func(x *removal){
	"git rm": func(x *removal) {
		x.git(x.clone, "rm", "-q", "-f", "sub")
		x.git(x.clone, "commit", "-q", "-m", "remove sub")
		x.git(x.clone, "push", "-q")
		if got := x.git(x.clone, "config", "--file", ".git/modules/sub/config", "core.worktree"); got != "../../../sub" {
			x.t.Fatalf("core.worktree is %q", got)
		}
	},
	"deinit": func(x *removal) {
		x.git(x.clone, "submodule", "deinit", "-q", "-f", "sub")
	},
	"checkout with submodule.recurse": func(x *removal) {
		x.git(x.clone, "-c", "submodule.recurse=true", "checkout", "-q", "-f", "HEAD^{/first}")
	},
}

func TestRemovableAfterASubmodulesCheckoutWasRemoved(t *testing.T) {
	for name, remove := range withoutCheckout {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			sub := x.withSubmodule()
			// git diff fails when it reads an order file that is not there.
			x.git(sub, "config", "diff.orderFile", ".gitorder")
			remove(x)
			if _, err := os.Lstat(filepath.Join(sub, ".git")); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("sub is still checked out: %v", err)
			}
			if err := x.check(); err != nil {
				t.Fatalf("nothing would be lost, and the check refuses: %v", err)
			}
			if entries, err := os.ReadDir(filepath.Join(x.root, scratchDir)); err != nil || len(entries) != 0 {
				t.Fatalf("the check leaves %v, %v", entries, err)
			}
		})
	}
}

// TestRefuseSubmoduleWithoutCheckout, where core.worktree names a directory
// that is gone.
func TestRefuseCommitOfASubmoduleRemovedWithGitRm(t *testing.T) {
	x := newRemoval(t)
	sub := x.withSubmodule()
	x.commit(sub, "t")
	x.git(x.clone, "add", "sub")
	x.git(x.clone, "commit", "-q", "-m", "move sub")
	x.git(x.clone, "push", "-q")
	withoutCheckout["git rm"](x)
	wantRefusal(t, x.check(), UnpushedRef, filepath.Join(".git", "modules", "sub"))
}

// What is only in the git directory refuses, whatever removed the checkout.
func TestRefuseWhatASubmoduleWithoutCheckoutHolds(t *testing.T) {
	for how, remove := range withoutCheckout {
		t.Run("linked worktree after "+how, func(t *testing.T) {
			x := newRemoval(t)
			x.git(x.withSubmodule(), "worktree", "add", "-q", "--detach", filepath.Join(x.tmp, "linked"))
			remove(x)
			wantRefusal(t, x.check(), Worktree, filepath.Join(".git", "modules", "sub"))
		})
	}
	// git takes the file out of the index with submodule.recurse.
	for _, how := range []string{"git rm", "deinit"} {
		for name, stage := range map[string]func(x *removal, sub string){
			"new file": func(x *removal, sub string) {
				x.write("sub/new", "work that is committed nowhere\n")
				x.git(sub, "add", "new")
			},
			"changed file": func(x *removal, sub string) {
				x.write("sub/s", "work that is committed nowhere\n")
				x.git(sub, "add", "s")
			},
			"removed file": func(x *removal, sub string) {
				x.commit(sub, "other")
				x.git(sub, "push", "-q")
				x.git(sub, "rm", "-q", "s")
			},
			"file before the first commit": func(x *removal, sub string) {
				x.git(sub, "checkout", "-q", "--orphan", "fresh")
			},
			"gitlink": func(x *removal, sub string) {
				x.git(sub, "config", "diff.ignoreSubmodules", "all")
				x.git(sub, "update-index", "--add", "--cacheinfo", "160000,"+x.git(sub, "rev-parse", "HEAD")+",inner")
			},
		} {
			t.Run(name+" staged after "+how, func(t *testing.T) {
				x := newRemoval(t)
				stage(x, x.withSubmodule())
				withoutCheckout[how](x)
				wantRefusal(t, x.check(), Staged, filepath.Join(".git", "modules", "sub"))
			})
		}
	}
}

// linkedGitDir are git directories that git reads with a link for what is a
// file or a directory in others.
var linkedGitDir = map[string]func(t *testing.T, dir string){
	"HEAD": func(t *testing.T, dir string) { // as core.preferSymlinkRefs makes it
		head := filepath.Join(dir, "HEAD")
		b, err := os.ReadFile(head)
		if err != nil {
			t.Fatal(err)
		}
		os.Remove(head)
		if err := os.Symlink(strings.TrimSpace(strings.TrimPrefix(string(b), "ref: ")), head); err != nil {
			t.Fatal(err)
		}
	},
	"objects": func(t *testing.T, dir string) {
		if err := os.Rename(filepath.Join(dir, "objects"), filepath.Join(dir, "objects.d")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("objects.d", filepath.Join(dir, "objects")); err != nil {
			t.Fatal(err)
		}
	},
}

func TestRefuseASubmoduleWithoutCheckoutWithALink(t *testing.T) {
	for what, link := range linkedGitDir {
		for how, remove := range withoutCheckout {
			for holds, hold := range map[Reason]func(x *removal, sub string){
				UnpushedRef: func(x *removal, sub string) {
					x.git(sub, "checkout", "-q", "-b", "wip")
					x.commit(sub, "t")
					x.git(sub, "checkout", "-q", "main")
				},
				Stash: func(x *removal, sub string) {
					x.write("sub/s", "work that is committed nowhere\n")
					x.git(sub, "stash", "-q")
				},
				"": func(*removal, string) {},
			} {
				t.Run(fmt.Sprintf("%s after %s: %s", what, how, holds), func(t *testing.T) {
					x := newRemoval(t)
					hold(x, x.withSubmodule())
					remove(x)
					link(t, filepath.Join(x.clone, ".git", "modules", "sub"))
					if holds != "" {
						wantRefusal(t, x.check(), holds, filepath.Join(".git", "modules", "sub"))
					} else if err := x.check(); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func TestRefuseANestedBareRepositoryWithALink(t *testing.T) {
	for what, link := range linkedGitDir {
		t.Run(what, func(t *testing.T) {
			x := newRemoval(t)
			x.r.Disposable = []string{"cache"}
			os.Mkdir(filepath.Join(x.clone, "cache"), 0o700)
			bare := filepath.Join(x.clone, "cache", "b.git")
			x.git(x.tmp, "clone", "-q", "--bare", x.bare, bare)
			link(t, bare)
			if err := x.check(); err != nil {
				t.Fatalf("pushed bare repository: %v", err)
			}
			x.commit(x.clone, "b")
			x.git(x.clone, "push", "-q", bare, "main:wip")
			x.git(x.clone, "reset", "-q", "--hard", "origin/main")
			x.git(x.clone, "reflog", "expire", "--expire=now", "--all")
			x.git(x.clone, "update-ref", "-d", "ORIG_HEAD")
			wantRefusal(t, x.check(), UnpushedRef, filepath.Join("cache", "b.git"))
		})
	}
}

// What is under modules and is neither a git directory nor a directory on
// the way to one cannot be told.
func TestRefuseWhatIsNoGitDirectoryUnderModules(t *testing.T) {
	for name, change := range map[string]func(dir string) error{
		"lost its HEAD":    func(dir string) error { return os.Remove(filepath.Join(dir, "HEAD")) },
		"lost its objects": func(dir string) error { return os.Rename(filepath.Join(dir, "objects"), filepath.Join(dir, "o")) },
		"HEAD a directory": func(dir string) error {
			return errors.Join(os.Remove(filepath.Join(dir, "HEAD")), os.Mkdir(filepath.Join(dir, "HEAD"), 0o700))
		},
		"a file":        func(dir string) error { return os.WriteFile(filepath.Join(dir, "..", "notes"), nil, 0o600) },
		"a file deeper": func(dir string) error { return os.WriteFile(filepath.Join(dir, "..", "a", "notes"), nil, 0o600) },
		"a link": func(dir string) error {
			return errors.Join(os.Rename(dir, filepath.Join(dir, "..", "..", "sub.git")), os.Symlink("../sub.git", dir))
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			x.withSubmodule()
			withoutCheckout["deinit"](x)
			dir := filepath.Join(x.clone, ".git", "modules", "sub")
			if err := os.MkdirAll(filepath.Join(dir, "..", "a", "b"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := x.check(); err != nil {
				t.Fatalf("empty directories: %v", err)
			}
			if err := change(dir); err != nil {
				t.Fatal(err)
			}
			var ref *Refusal
			if err := x.check(); !errors.As(err, &ref) || ref.Reason != Unreadable && ref.Reason != GitError {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// git rm leaves the index and core.worktree: git did not empty this one.
func TestRefuseEveryFileRemovedInASubmoduleRemovedWithGitRm(t *testing.T) {
	x := newRemoval(t)
	x.git(x.withSubmodule(), "rm", "-q", "-r", ".")
	withoutCheckout["git rm"](x)
	wantRefusal(t, x.check(), Staged, filepath.Join(".git", "modules", "sub"))
}

// A check runs no filter that a repository below the workspace configures,
// and still sees what is modified there.
func TestCheckRunsNoFilterOfARepositoryBelow(t *testing.T) {
	for name, add := range map[string]func(x *removal) string{
		"submodule": func(x *removal) string { return x.withSubmodule() },
		"submodule of a submodule": func(x *removal) string {
			sub := x.withSubmodule()
			x.git(sub, "-c", "protocol.file.allow=always", "submodule", "add", "-q", x.bareWithCommit("inner"), "inner")
			x.git(sub, "commit", "-q", "-m", "add inner")
			x.git(sub, "push", "-q")
			x.git(x.clone, "commit", "-q", "-a", "-m", "move sub")
			x.git(x.clone, "push", "-q")
			return filepath.Join(sub, "inner")
		},
		"link in the place of a submodule": func(x *removal) string {
			sub := x.withSubmodule()
			other := filepath.Join(x.tmp, "other")
			x.git(x.tmp, "clone", "-q", filepath.Join(x.tmp, "remote", "sub.git"), other)
			os.RemoveAll(sub)
			if err := os.Symlink(other, sub); err != nil {
				x.t.Fatal(err)
			}
			return other
		},
		"nested repository": func(x *removal) string {
			x.r.Disposable = []string{"cache"}
			x.write(".git/info/exclude", "cache/\n")
			dir := filepath.Join(x.clone, "cache", "nested")
			x.git(x.tmp, "clone", "-q", x.bareWithCommit("nested"), dir)
			return dir
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			dir := add(x)
			ran := filepath.Join(x.tmp, "ran")
			x.git(dir, "config", "filter.x.clean", "touch "+ran+"; cat")
			attributes := x.git(dir, "rev-parse", "--path-format=absolute", "--git-path", "info/attributes")
			os.MkdirAll(filepath.Dir(attributes), 0o700)
			if err := os.WriteFile(attributes, []byte("* filter=x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "s")
			// Of the size the index has, or git does not read it.
			if err := os.WriteFile(file, []byte("t\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			err := x.check()
			if _, rerr := os.Lstat(ran); rerr == nil {
				t.Fatal("the check ran the filter that the repository's configuration names")
			}
			var ref *Refusal
			if !errors.As(err, &ref) {
				t.Fatalf("got %v, want a refusal", err)
			}
			want := Modified
			if strings.HasPrefix(name, "link ") && refusesLink(err) {
				want = GitError
			}
			if ref.Reason != want {
				t.Fatalf("got %v, want %s", err, want)
			}
		})
	}
}

// The git directory that git rm left, moved to where git says nothing about
// it, still has those of its own submodules.
func TestRefuseSubmoduleOfAMovedGitDirectory(t *testing.T) {
	x := newRemoval(t)
	sub := x.withSubmodule()
	x.git(sub, "-c", "protocol.file.allow=always", "submodule", "add", "-q", x.bareWithCommit("inner"), "inner")
	x.git(sub, "commit", "-q", "-m", "add inner")
	x.git(sub, "push", "-q")
	x.git(x.clone, "add", "sub")
	x.git(x.clone, "commit", "-q", "-m", "move sub")
	x.git(x.clone, "push", "-q")
	x.commit(filepath.Join(sub, "inner"), "work")
	withoutCheckout["git rm"](x)
	x.r.Disposable = []string{"cache"}
	os.Mkdir(filepath.Join(x.clone, "cache"), 0o700)
	moved := filepath.Join(x.clone, "cache", "sub.git")
	if err := os.Rename(filepath.Join(x.clone, ".git", "modules", "sub"), moved); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, x.check(), UnpushedRef, filepath.Join("cache", "sub.git", "modules", "inner"))
}

// git takes a directory with HEAD and a commondir for a git directory; what it
// leads to needs no HEAD for that.
func TestRefuseGitDirectoryWithACommonDirectory(t *testing.T) {
	named := func(t *testing.T, x *removal, store, n string) {
		if err := os.Symlink(store, filepath.Join(n, strings.Repeat("a", 40))); err != nil {
			t.Fatal(err)
		}
	}
	for name, lay := range map[string]struct {
		dir, common string
		other       func(t *testing.T, x *removal, store, n string)
	}{
		"in the git directory": {dir: filepath.Join(".git", "n"), common: "../store\n"},
		"in the work tree":     {dir: "n", common: "../.git/store\r\n"},
		"absolute":             {dir: "n", common: "/"},
		"commondir is a link": {dir: "n", common: "../.git/store", other: func(t *testing.T, x *removal, store, n string) {
			p := filepath.Join(n, "commondir")
			if err := errors.Join(os.Rename(p, filepath.Join(n, "x")), os.Symlink("x", p)); err != nil {
				t.Fatal(err)
			}
		}},
		"named as an id":    {dir: "n", common: strings.Repeat("a", 40) + "\n", other: named},
		"empty":             {dir: "n"}, // as a crash leaves it
		"among the refs":    {dir: ".git/refs/n", common: "../../store"},
		"among the reflogs": {dir: ".git/logs/n", common: strings.Repeat("a", 40) + "\n", other: named},
		"named as a ref's":  {dir: ".git/refs/n", common: strings.Repeat("a", 40) + "\n", other: named},
		"objects is a link": {dir: "n", common: "../.git/store", other: func(t *testing.T, x *removal, store, n string) {
			p := filepath.Join(store, "objects")
			if err := errors.Join(os.Rename(p, p+"2"), os.Symlink("objects2", p)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			store, n := filepath.Join(x.clone, ".git", "store"), filepath.Join(x.clone, lay.dir)
			x.git(x.tmp, "clone", "-q", "--bare", x.bare, store)
			id := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
			x.git(x.clone, "push", "-q", store, id+":refs/heads/wip")
			if lay.dir == "n" {
				x.write(".gitignore", "n\n")
				x.git(x.clone, "add", ".gitignore")
				x.git(x.clone, "commit", "-q", "-m", "i")
				x.git(x.clone, "push", "-q", "origin", "main")
			}
			if err := os.MkdirAll(n, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(store, "HEAD"), filepath.Join(n, "HEAD")); err != nil {
				t.Fatal(err)
			}
			if lay.common == "/" {
				lay.common = store
			}
			if err := os.WriteFile(filepath.Join(n, "commondir"), []byte(lay.common), 0o600); err != nil {
				t.Fatal(err)
			}
			if lay.other != nil {
				lay.other(t, x, store, n)
			}
			os.Remove(filepath.Join(x.clone, ".git", "objects", id[:2], id[2:]))
			if lay.common != "" {
				if got := x.git(n, "--git-dir=.", "rev-parse", "wip"); got != id {
					t.Fatal(got)
				}
			}
			x.r.Disposable = []string{"n"}
			wantRefusal(t, x.check(), Worktree, lay.dir)
			if name == "named as a ref's" {
				return // without objects, a ref like any other
			}
			// Both may be back.
			if err := os.Rename(filepath.Join(store, "objects"), filepath.Join(store, "o")); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), Worktree, lay.dir)
			if err := os.Rename(store, filepath.Join(x.tmp, "gone")); err != nil {
				t.Fatal(err)
			}
			wantRefusal(t, x.check(), Worktree, lay.dir)
		})
	}
}

// With a commondir, git does not look at the objects and refs of a repository.
func TestRefuseRepositoryWithACommonDirectory(t *testing.T) {
	for name, dir := range map[string]string{
		"bare":      filepath.Join(".git", "n"),
		"submodule": filepath.Join(".git", "modules", "n"),
		"nested":    filepath.Join("n", ".git"),
		"workspace": ".git",
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			other, n := filepath.Join(x.tmp, "other.git"), filepath.Join(x.clone, dir)
			x.git(x.tmp, "clone", "-q", "--bare", x.bare, other)
			x.write(".git/info/exclude", "/n/\n")
			switch name {
			case "nested":
				x.git(x.tmp, "clone", "-q", x.bare, filepath.Dir(n))
			case "workspace":
			default:
				x.git(x.tmp, "clone", "-q", "--bare", x.bare, n)
			}
			x.git(n, "--git-dir=.", "update-ref", "refs/heads/wip", x.git(n, "--git-dir=.", "commit-tree", "-m", "w", "HEAD^{tree}"))
			if err := os.WriteFile(filepath.Join(n, "commondir"), []byte(other+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			x.r.Disposable = []string{"n"}
			want := dir
			switch name {
			case "nested":
				want = "n"
			case "workspace":
				want = ""
			}
			wantRefusal(t, x.check(), Worktree, want)
		})
	}
}

// The git directory may be outside the workspace, and what its common directory
// has in it.
func TestRefuseCommonDirectoryOfAGitDirectoryElsewhere(t *testing.T) {
	for _, name := range []string{"link", "file"} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			dir, gd := filepath.Join(x.clone, ".git"), filepath.Join(x.tmp, "gd")
			work := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
			x.write(".git/info/exclude", "/store/\n")
			store := filepath.Join(x.clone, "store")
			if err := errors.Join(os.Rename(dir, gd), os.Mkdir(store, 0o700)); err != nil {
				t.Fatal(err)
			}
			if name == "link" {
				if err := os.Symlink(gd, dir); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(dir, []byte("gitdir: "+gd+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, e := range []string{"objects", "refs", "packed-refs", "config", "info"} {
				if err := os.Rename(filepath.Join(gd, e), filepath.Join(store, e)); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(gd, "commondir"), []byte(store+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gd, "packed-refs"), []byte("# pack-refs with: peeled fully-peeled sorted \n"+work+" refs/heads/private\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := x.git(x.clone, "cat-file", "-t", work); got != "commit" {
				t.Fatal(got)
			}
			x.r.Disposable = []string{"store"}
			wantRefusal(t, x.check(), Worktree, "")
		})
	}
}

// The workspace itself may be such a directory, beside its .git.
func TestRefuseWorkspaceWithACommonDirectory(t *testing.T) {
	x := newRemoval(t)
	store := filepath.Join(x.clone, ".git", "store")
	x.git(x.tmp, "clone", "-q", "--bare", x.bare, store)
	id := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
	x.git(x.clone, "push", "-q", store, id+":refs/heads/wip")
	x.git(x.clone, "checkout", "-q", "--orphan", "none")
	x.git(x.clone, "rm", "-rfq", ".")
	x.write(".git/info/exclude", "/HEAD\n/commondir\n")
	x.write("commondir", ".git/store\n")
	if err := os.Rename(filepath.Join(store, "HEAD"), filepath.Join(x.clone, "HEAD")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(x.clone, ".git", "objects", id[:2], id[2:]))
	if got := x.git(x.clone, "--git-dir=.", "rev-parse", "wip"); got != id {
		t.Fatal(got)
	}
	x.r.Disposable = []string{"HEAD", "commondir"}
	wantRefusal(t, x.check(), Worktree, "")
}

func TestRefuseCommonDirectoryThatIsALinkToNothing(t *testing.T) {
	x := newRemoval(t)
	if err := os.Mkdir(filepath.Join(x.clone, ".git", "n"), 0o700); err != nil {
		t.Fatal(err)
	}
	x.write(".git/n/HEAD", "ref: refs/heads/main\n")
	if err := os.Symlink("nothing", filepath.Join(x.clone, ".git", "n", "commondir")); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, x.check(), Unreadable, "")
}

// The HEAD of the git directory of a linked worktree that was moved may alone
// name a commit of the repository.
func TestRefuseMovedGitDirectoryOfALinkedWorktree(t *testing.T) {
	for name, common := range map[string]string{"as it was": "", "to the repository": "../.git\n"} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			x.write(".gitignore", "n\n")
			x.git(x.clone, "add", ".gitignore")
			x.git(x.clone, "commit", "-q", "-m", "i")
			x.git(x.clone, "push", "-q", "origin", "main")
			tree := filepath.Join(x.tmp, "tree")
			x.git(x.clone, "worktree", "add", "-q", "--detach", tree)
			x.commit(tree, "w")
			from, to := filepath.Join(x.clone, ".git", "worktrees"), filepath.Join(x.clone, "n")
			if err := errors.Join(os.Rename(filepath.Join(from, "tree"), to), os.Remove(from)); err != nil {
				t.Fatal(err)
			}
			if common != "" {
				if err := os.WriteFile(filepath.Join(to, "commondir"), []byte(common), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			x.r.Disposable = []string{"n"}
			wantRefusal(t, x.check(), Worktree, "n")
		})
	}
}

// Branches may be named as the files of a git directory are.
func TestRemovableWithBranchesNamedAsGitsFiles(t *testing.T) {
	x := newRemoval(t)
	for _, name := range []string{"HEAD", "commondir", "deep/HEAD", "deep/commondir", "dir/HEAD", "dir/commondir/x"} {
		x.git(x.clone, "push", "-q", "origin", "main:refs/heads/"+name)
	}
	x.git(x.clone, "fetch", "-q", "origin", "+refs/heads/*:refs/remotes/origin/*")
	x.git(x.clone, "update-ref", "refs/HEAD", "main")
	x.git(x.clone, "update-ref", "refs/commondir", "main")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// A linked worktree of a bare repository is elsewhere, and needs it.
func TestRefuseLinkedWorktreeOfANestedBareRepository(t *testing.T) {
	x := newRemoval(t)
	x.r.Disposable = []string{"cache"}
	os.Mkdir(filepath.Join(x.clone, "cache"), 0o700)
	bare := filepath.Join(x.clone, "cache", "b.git")
	x.git(x.tmp, "clone", "-q", "--bare", x.bare, bare)
	if err := x.check(); err != nil {
		t.Fatalf("pushed bare repository: %v", err)
	}
	x.git(bare, "worktree", "add", "-q", "--detach", filepath.Join(x.tmp, "linked"))
	wantRefusal(t, x.check(), Worktree, filepath.Join("cache", "b.git"))
}

// A plain clone, which is what Maker.Clone makes, leaves the directory of a
// submodule empty and no repository. git reports nothing below it: not as
// untracked, not as ignored.
func TestRefuseAnythingInTheDirectoryOfASubmoduleNotCheckedOut(t *testing.T) {
	x := newRemoval(t)
	sub := x.bareWithCommit("sub")
	for _, p := range []string{"sub", "deps/a b\tü"} {
		x.git(x.clone, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--name", strconv.Itoa(len(p)), sub, p)
	}
	x.git(x.clone, "commit", "-q", "-m", "add sub")
	x.git(x.clone, "push", "-q")
	if err := x.check(); err != nil {
		t.Fatalf("every submodule is checked out: %v", err)
	}

	m := Maker{Root: x.root, Environ: x.env}
	ws, err := m.Clone(context.Background(), 7, "file://"+x.bare, nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func() error { return x.r.Check(context.Background(), ws) }
	put := func(name string) {
		t.Helper()
		p := filepath.Join(ws, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("work that is committed nowhere\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		put  func()
		want string // what the refusal names
	}{
		{"a file", func() { put("sub/notes.txt") }, "sub/notes.txt"},
		{"a file in a directory", func() { put("sub/d/e/notes.txt") }, "sub/d/e/notes.txt"},
		{"a file after an empty directory", func() {
			os.MkdirAll(filepath.Join(ws, "sub", "a"), 0o700)
			put("sub/b/notes.txt")
		}, "sub/b/notes.txt"},
		{"an ignored, disposable name", func() { put("sub/x.log") }, "sub/x.log"},
		{"a directory", func() { os.MkdirAll(filepath.Join(ws, "sub", "d"), 0o700) }, "sub/d"},
		{"a link", func() { os.Symlink("nowhere", filepath.Join(ws, "sub", "l")) }, "sub/l"},
		{"below a path git quotes", func() { put("deps/a b\tü/notes.txt") }, "deps/a b\tü/notes.txt"},
		// find takes it for a repository, but it has no work tree whose
		// files are checked.
		{"a bare repository", func() {
			x.git(x.tmp, "clone", "-q", "--bare", sub, filepath.Join(ws, "sub"))
			put("sub/notes.txt")
		}, "sub/HEAD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x.r.Disposable = []string{"*.log"}
			if err := check(); err != nil {
				t.Fatalf("a new workspace: %v", err)
			}
			t.Cleanup(func() {
				for _, p := range []string{"sub", "deps/a b\tü"} {
					dir := filepath.Join(ws, p)
					os.RemoveAll(dir)
					os.Mkdir(dir, 0o700)
				}
			})
			tc.put()
			if got := x.git(ws, "status", "--porcelain", "--untracked-files=all", "--ignored"); got != "" {
				t.Fatalf("git status reports it after all:\n%s", got)
			}
			err := check()
			wantRefusal(t, err, Untracked, "")
			if d := err.(*Refusal).Detail; d != tc.want {
				t.Fatalf("the refusal names %q, want %q", d, tc.want)
			}
		})
	}
}

// The same one level down: a submodule that is checked out, but not its own.
func TestRefuseAnythingInTheDirectoryOfANestedSubmoduleNotCheckedOut(t *testing.T) {
	x := newRemoval(t)
	inner := x.bareWithCommit("inner")
	outer := x.bareWithCommit("outer")
	work := filepath.Join(x.tmp, "outer-work")
	x.git(work, "-c", "protocol.file.allow=always", "submodule", "add", "-q", inner, "in")
	x.git(work, "commit", "-q", "-m", "add in")
	x.git(work, "push", "-q", outer, "main")
	x.git(x.clone, "-c", "protocol.file.allow=always", "submodule", "add", "-q", outer, "out")
	x.git(x.clone, "commit", "-q", "-m", "add out")
	x.git(x.clone, "push", "-q")
	if err := x.check(); err != nil {
		t.Fatalf("untouched: %v", err)
	}
	x.write("out/in/notes.txt", "work that is committed nowhere\n")
	err := x.check()
	wantRefusal(t, err, Untracked, "out")
	if d := err.(*Refusal).Detail; d != "in/notes.txt" {
		t.Fatalf("the refusal names %q", d)
	}
}

func TestRefuseNestedRepositoryWithUnpushedCommit(t *testing.T) {
	x := newRemoval(t)
	nested := filepath.Join(x.clone, "nested")
	os.Mkdir(nested, 0o700)
	x.git(nested, "init", "-q", "-b", "main")
	x.commit(nested, "n")
	x.git(x.clone, "add", "nested") // a gitlink with no .gitmodules
	x.git(x.clone, "commit", "-q", "-m", "nested")
	x.git(x.clone, "push", "-q")
	wantRefusal(t, x.check(), UnpushedRef, "nested")
}

// A bare repository in an ignored, disposable directory has no .git.
func TestRefuseNestedBareRepository(t *testing.T) {
	x := newRemoval(t)
	x.r.Disposable = []string{"cache"}
	os.Mkdir(filepath.Join(x.clone, "cache"), 0o700)
	own := filepath.Join(x.clone, "cache", "own.git")
	x.git(x.tmp, "init", "-q", "--bare", own)
	work := filepath.Join(x.tmp, "own-work")
	os.Mkdir(work, 0o700)
	x.git(work, "init", "-q", "-b", "main")
	x.commit(work, "o")
	x.git(work, "push", "-q", own, "main") // own.git has no remote
	wantRefusal(t, x.check(), UnpushedRef, filepath.Join("cache", "own.git"))
}

// A repository is found wherever it is, also in the git directory of another.
func TestRefuseRepositoryInAGitDirectory(t *testing.T) {
	x := newRemoval(t)
	x.withSubmodule()
	x.r.Disposable = []string{"cache", "nested"}
	for _, b := range []string{"b", "link"} {
		x.git(x.tmp, "clone", "-q", "--bare", x.bare, filepath.Join(x.clone, "cache", b))
	}
	linkedGitDir["objects"](t, filepath.Join(x.clone, "cache", "link"))
	x.git(x.tmp, "clone", "-q", x.bare, filepath.Join(x.clone, "nested"))
	x.write(".gitignore", "cache\nnested\n")
	x.git(x.clone, "add", ".gitignore")
	x.git(x.clone, "commit", "-q", "-m", "ignore")
	x.git(x.clone, "push", "-q")
	// refs/remotes/origin of each now has HEAD and objects, and refs.
	for _, dir := range []string{"", "sub", "cache/b"} {
		dir = filepath.Join(x.clone, dir)
		x.git(dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
		x.git(dir, "push", "-q", "-f", "origin", "HEAD:refs/heads/objects/x", "HEAD:refs/heads/refs/x")
		x.git(dir, "fetch", "-q", "origin")
		x.git(dir, "remote", "set-head", "origin", "main")
	}
	if err := checkNestedRepository(x); err != nil {
		t.Fatal(err)
	}
	x.git(filepath.Join(x.clone, "sub"), "reflog", "expire", "--expire=now", "--all")
	if err := checkNestedRepository(x); err != nil {
		t.Fatalf("with empty reflogs: %v", err)
	}
	for _, in := range []string{
		"cache/b/objects", "cache/link", ".git", ".git/hooks", ".git/modules/sub", "nested/.git/logs",
	} {
		for _, bare := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s bare=%v", in, bare), func(t *testing.T) {
				rel := filepath.Join(filepath.FromSlash(in), "n")
				n := filepath.Join(x.clone, rel)
				defer os.RemoveAll(n)
				work := n
				if bare {
					work = filepath.Join(t.TempDir(), "w")
					x.git(x.tmp, "clone", "-q", "--bare", x.bare, n)
				}
				x.git(x.tmp, "clone", "-q", x.bare, work)
				if err := checkNestedRepository(x); err != nil {
					t.Fatalf("clean and pushed: %v", err)
				}
				if !bare {
					if err := os.WriteFile(filepath.Join(n, "new"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					wantRefusal(t, checkNestedRepository(x), Untracked, rel)
					os.Remove(filepath.Join(n, "new"))
				}
				x.commit(work, "work")
				if bare {
					x.git(work, "push", "-q", n, "HEAD:wip")
				}
				wantRefusal(t, checkNestedRepository(x), UnpushedRef, rel)
			})
		}
	}
}

// A git directory that lost its refs is not taken for the refs of a remote.
func TestRefuseBrokenRepositoryInRefs(t *testing.T) {
	for _, in := range []string{"refs/archive", "refs/remotes/archive", "logs/archive", "logs/refs/remotes/archive", "hooks/archive"} {
		x := newRemoval(t)
		n := filepath.Join(x.clone, ".git", filepath.FromSlash(in))
		x.git(x.tmp, "clone", "-q", "--bare", x.bare, n)
		os.RemoveAll(filepath.Join(n, "refs"))
		if in == "hooks/archive" {
			if err := os.WriteFile(filepath.Join(n, "HEAD"), []byte("ref: refs/remotes/origin/main\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := x.check()
		wantRefusal(t, err, GitError, "")
		if d := err.(*Refusal).Detail; !strings.Contains(d, "not a git repository") {
			t.Fatal(d)
		}
	}
}

// A repository is not taken for the refs of a remote by its HEAD.
func TestRefuseRepositoryInRefs(t *testing.T) {
	ids := strings.Repeat("0", 40) + " " + strings.Repeat("0", 40) + " "
	for name, tc := range map[string]struct{ in, head string }{
		"refs":            {"refs/remotes/.n", "ref: refs/remotes/origin/main\n"},
		"logs":            {"logs/refs/remotes/n", ids + "\n"},
		"logs, with link": {"logs/refs/remotes/l", ids + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			n := filepath.Join(x.clone, ".git", filepath.FromSlash(tc.in))
			x.git(x.tmp, "clone", "-q", "--bare", x.bare, n)
			x.git(x.clone, "push", "-q", n, x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")+":refs/heads/wip")
			x.git(n, "gc", "-q")
			p := filepath.Join(n, "HEAD")
			os.Remove(p)
			if strings.HasSuffix(name, "link") {
				x.symlink(filepath.Join(x.tmp, "HEAD"), p)
				p = filepath.Join(x.tmp, "HEAD")
			}
			if err := os.WriteFile(p, []byte(tc.head), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := x.check(); err == nil {
				t.Fatal("the check passed; only that repository has the commit")
			}
		})
	}
}

// A repository whose files all start as a reflog does, one of which says where
// its objects are.
func TestRefuseRepositoryOfReflogs(t *testing.T) {
	zero := strings.Repeat("0", 40)
	for name, want := range map[string]Reason{"commondir": Worktree, "objects/info/alternates": GitError} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			dir := filepath.Join(x.clone, ".git")
			store, n := filepath.Join(dir, "store"), filepath.Join(dir, "logs", "n")
			x.git(x.tmp, "clone", "-q", "--bare", x.bare, store)
			id := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
			x.git(x.clone, "push", "-q", store, id+":refs/heads/wip")
			os.Remove(filepath.Join(store, "HEAD")) // nothing but objects to look at
			line := id + " " + zero + " x"
			file := filepath.Join(n, filepath.FromSlash(name))
			to := line + "\n../../../store/objects" // from n/objects
			if name == "commondir" {
				to = line + "/../../../store" // from n
				if err := os.MkdirAll(filepath.Join(n, line), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, d := range []string{filepath.Dir(file), filepath.Join(n, "objects"), filepath.Join(n, "refs")} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for p, content := range map[string]string{filepath.Join(n, "HEAD"): line + "\n", file: to + "\n"} {
				if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := x.git(n, "rev-parse", "HEAD^{commit}"); !strings.HasSuffix(got, id) {
				t.Fatalf("the repository is at %s, not at %s", got, id)
			}
			os.Remove(filepath.Join(dir, "objects", id[:2], id[2:]))
			wantRefusal(t, x.check(), want, filepath.Join(".git", "logs", "n"))
		})
	}
}

// The refs of a git directory that has them elsewhere, or in no files, or that
// has a link for HEAD or objects.
func TestRefuseFilesInRefsThatGitDoesNotUse(t *testing.T) {
	for name, n := range map[string]string{"reftable": "n", "commondir": filepath.Join("modules", "s", ".git")} {
		x := newRemoval(t)
		n := filepath.Join(x.clone, ".git", n)
		x.git(x.tmp, "clone", "-q", "--bare", x.bare, n)
		d := filepath.Join(n, "refs", "n")
		os.MkdirAll(filepath.Join(d, "objects"), 0o700)
		os.MkdirAll(filepath.Join(n, name), 0o700)
		if err := os.WriteFile(filepath.Join(d, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		c := &checker{ctx: context.Background(), top: x.clone}
		if c.onlyRefs(n, d) {
			t.Fatalf("with a %s", name)
		}
		os.Remove(filepath.Join(n, name))
		if !c.onlyRefs(n, d) {
			t.Fatalf("with no %s", name)
		}
		for _, name := range []string{"HEAD", "objects"} {
			if err := os.Rename(filepath.Join(n, name), filepath.Join(x.tmp, name)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(x.tmp, name), filepath.Join(n, name)); err != nil {
				t.Fatal(err)
			}
			if c.onlyRefs(n, d) {
				t.Fatalf("with a link for %s", name)
			}
			os.Remove(filepath.Join(n, name))
			if err := os.Rename(filepath.Join(x.tmp, name), filepath.Join(n, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// What has the name of no ref, or more in it than a ref, git does not read.
func TestRefuseRefsThatGitDoesNotRead(t *testing.T) {
	x := newRemoval(t)
	git := filepath.Join(x.clone, ".git")
	id := x.git(x.clone, "commit-tree", "-m", "w", "HEAD^{tree}")
	ref, log := id+"\n", id+" "+id+" \n"
	for p, content := range map[string]string{
		"refs/.n/m": ref, "refs/.n/x/m": ref, "refs/n/.m": ref, "refs/n/m.lock": ref, "refs/n/..m": ref, "refs/n/m.": ref, "refs/n/@{m": ref,
		"refs/n/m ": ref, "refs/n/m\t": ref, "refs/n/m\\": ref, "logs/.n/m": log, "hooks/n/m": ref,
		"refs/n/m": "ref: refs/remotes/origin/main\n" + ref,
		"refs/n/l": "ref: refs/" + strings.Repeat("l", 4096) + "\n" + ref, "refs/n/commondir": ref, "refs/n/objects/info/alternates": ref,
		"refs/n/Commondir": ref, "refs/n/objects/info/Alternates": ref,
	} {
		d := filepath.Dir(filepath.Join(git, filepath.FromSlash(p)))
		if err := os.MkdirAll(filepath.Join(d, "objects"), 0o700); err != nil {
			t.Fatal(err)
		}
		for p, content := range map[string]string{filepath.Join(d, "HEAD"): content, filepath.Join(git, filepath.FromSlash(p)): content} {
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := x.check()
		wantRefusal(t, err, GitError, "")
		if d := err.(*Refusal).Detail; !strings.Contains(d, "not a git repository") {
			t.Fatalf("%q: %s", p, d)
		}
		for _, d := range []string{"refs/n", "refs/.n", "logs/.n", "hooks/n"} {
			os.RemoveAll(filepath.Join(git, filepath.FromSlash(d)))
		}
	}
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// A pipe is not read.
func TestRefuseFIFOAsHEAD(t *testing.T) {
	x := newRemoval(t)
	d := filepath.Join(x.clone, ".git", "logs", "d")
	os.MkdirAll(filepath.Join(d, "objects"), 0o700)
	if err := syscall.Mkfifo(filepath.Join(x.tmp, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.symlink(filepath.Join(x.tmp, "fifo"), filepath.Join(d, "HEAD"))
	x.r.Timeout = 10 * time.Second
	wantRefusal(t, x.check(), GitError, "")
}

// A directory whose HEAD is no file, or objects no directory.
func TestRemovableWithDirectoriesLikeAGitDirectory(t *testing.T) {
	x := newRemoval(t)
	for _, p := range []string{"api/HEAD/f", "api/objects/f", "lists/HEAD", "lists/objects"} {
		os.MkdirAll(filepath.Dir(filepath.Join(x.clone, p)), 0o700)
		x.write(p, "x\n")
	}
	x.git(x.clone, "add", ".")
	x.git(x.clone, "commit", "-q", "-m", "more")
	x.git(x.clone, "push", "-q")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

func TestRefuseRemoteThatIsAnotherWorkspace(t *testing.T) {
	x := newRemoval(t)
	other := filepath.Join(x.root, Dir, "c", "s", "other")
	x.git(x.tmp, "clone", "-q", x.bare, other)
	x.git(x.clone, "remote", "set-url", "origin", other)
	wantRefusal(t, x.check(), RemoteIsLocal, "")
}

func (x *removal) symlink(target, name string) string {
	x.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		x.t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		x.t.Fatal(err)
	}
	return name
}

// A local remote address is resolved the way git resolves it. Each
// address below leads git to the sibling workspace's repository, at
// <root>/workspaces/c/s/other/b.git, or cannot be resolved, so it does not
// count.
func TestRefuseLocalRemoteResolvedLikeGit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason Reason
		addr   func(x *removal, b string) string
	}{
		// ".." after a symlink goes up from the link's target. As text
		// this is <tmp>/l/root/..., outside the root.
		{"dot-dot after a symlink", RemoteIsLocal, func(x *removal, b string) string {
			return x.dotDotLink() + "/../root/" + Dir + "/c/s/other/b.git"
		}},
		{"file URL with dot-dot after a symlink", RemoteIsLocal, func(x *removal, b string) string {
			return "file://" + x.dotDotLink() + "/../root/" + Dir + "/c/s/other/b.git"
		}},
		// git tries <path>.git when <path> does not exist.
		{"name without .git", RemoteIsLocal, func(x *removal, b string) string {
			return x.symlink(filepath.Dir(b), filepath.Join(x.tmp, "link2")) + "/b"
		}},
		// git follows a .git file, in a directory or as the path itself.
		{"directory with a .git file", RemoteIsLocal, func(x *removal, b string) string {
			g := filepath.Join(x.tmp, "g")
			os.Mkdir(g, 0o700)
			os.WriteFile(filepath.Join(g, ".git"), []byte("gitdir: "+b+"\n"), 0o600)
			return g
		}},
		{"relative .git file", RemoteIsLocal, func(x *removal, b string) string {
			g := filepath.Join(x.tmp, "g")
			os.Mkdir(g, 0o700)
			os.WriteFile(filepath.Join(g, ".git"), []byte("gitdir: ../root/"+Dir+"/c/s/other/b.git\n"), 0o600)
			return g
		}},
		{"a .git file", RemoteIsLocal, func(x *removal, b string) string {
			g := filepath.Join(x.tmp, "gitfile")
			os.WriteFile(g, []byte("gitdir: "+b+"\n"), 0o600)
			return g
		}},
		// A linked worktree's git directory reads the refs and objects
		// of the common directory it names.
		{"worktree git directory", RemoteIsLocal, func(x *removal, b string) string {
			return x.worktreeGitDir(b)
		}},
		{"worktree git directory, relative", RemoteIsLocal, func(x *removal, b string) string {
			return x.worktreeGitDir("../root/" + Dir + "/c/s/other/b.git")
		}},
		// git expands a leading ~/ to $HOME, which is x.tmp.
		{"home", RemoteIsLocal, func(x *removal, b string) string {
			return "~/root/" + Dir + "/c/s/other/b.git"
		}},
		{"another user's home", RemoteUnresolved, func(x *removal, b string) string {
			return "~nobody/root/" + Dir + "/c/s/other/b.git"
		}},
		{"symlink loop", RemoteUnresolved, func(x *removal, b string) string {
			loop := filepath.Join(x.tmp, "loop")
			return x.symlink(loop, loop) + "/b.git"
		}},
		{"undecodable file URL", RemoteUnresolved, func(x *removal, b string) string {
			return "file://" + x.tmp + "/%zz"
		}},
		// upload-pack drops trailing slashes before it tries <path>.git.
		{"trailing slash", RemoteIsLocal, func(x *removal, b string) string {
			return x.symlink(filepath.Dir(b), filepath.Join(x.tmp, "link2")) + "/b/"
		}},
		// git decodes the whole URL before it takes the host: the path
		// starts at the decoded slash.
		{"file URL with an encoded slash in the host", RemoteIsLocal, func(x *removal, b string) string {
			return "file://x%2F" + b[1:]
		}},
		// Nothing there that git would read, or a .git file naming
		// nothing: what git does instead cannot be told.
		{"nothing at the address", RemoteUnresolved, func(x *removal, b string) string {
			return filepath.Join(x.tmp, "missing.git")
		}},
		{"empty .git file", RemoteUnresolved, func(x *removal, b string) string {
			g := filepath.Join(x.tmp, "gitfile")
			os.WriteFile(g, []byte("gitdir: \n"), 0o600)
			return g
		}},
		{".git file naming nothing", RemoteUnresolved, func(x *removal, b string) string {
			g := filepath.Join(x.tmp, "gitfile")
			os.WriteFile(g, []byte("gitdir: "+filepath.Join(x.tmp, "missing.git")+"\n"), 0o600)
			return g
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newRemoval(t)
			b := filepath.Join(x.root, Dir, "c", "s", "other", "b.git")
			x.git(x.tmp, "clone", "-q", "--bare", x.bare, b)
			x.git(x.clone, "remote", "set-url", "origin", tc.addr(x, b))
			wantRefusal(t, x.check(), tc.reason, "")
		})
	}
}

// A ~/ address outside every root counts: it is $HOME's.
func TestRemoteByHomeOutsideTheRootCounts(t *testing.T) {
	x := newRemoval(t)
	x.git(x.clone, "remote", "set-url", "origin", "~/remote/repo.git") // HOME is x.tmp
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// worktreeGitDir is <tmp>/wt, a linked worktree's git directory whose
// commondir file holds common.
func (x *removal) worktreeGitDir(common string) string {
	d := filepath.Join(x.tmp, "wt")
	os.Mkdir(d, 0o700)
	os.WriteFile(filepath.Join(d, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600)
	os.WriteFile(filepath.Join(d, "commondir"), []byte(common+"\n"), 0o600)
	return d
}

// git applies url.<base>.insteadOf to the address the check fetches as
// well: a rule that sends it to another workspace makes it not count.
// A remote outside the root can keep its objects in the workspace through
// its own objects/info/alternates: git serves them as the remote's, and
// they go with the workspace. The workspace has a commit only there.
func TestRefuseRemoteBorrowingFromTheWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason Reason
		remote func(x *removal) string
	}{
		{"absolute", RemoteIsLocal, func(x *removal) string {
			return x.shared(x.clone, "r.git")
		}},
		{"relative", RemoteIsLocal, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			rel, err := filepath.Rel(filepath.Join(r, "objects"), filepath.Join(x.clone, ".git", "objects"))
			if err != nil {
				x.t.Fatal(err)
			}
			x.alternates(r, rel+"\n")
			return r
		}},
		// ".." after a symlink goes up from the link's target. As text
		// this is <tmp>/l/root/..., outside the root.
		{"dot-dot after a symlink", RemoteIsLocal, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			x.alternates(r, x.dotDotLink()+"/../root/"+Dir+"/c/s/k/.git/objects\n")
			return r
		}},
		// remote -> a repository outside the root -> the workspace.
		{"chain", RemoteIsLocal, func(x *removal) string {
			return x.shared(x.shared(x.clone, "m.git"), "r.git")
		}},
		// git reads # lines as comments and unquotes a C-quoted path.
		// \057 is "/": the path leads through <tmp>/l2, a link outside
		// the root, into the workspace's .git.
		{"quoted", RemoteIsLocal, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			l2 := x.symlink(filepath.Join(x.clone, ".git"), filepath.Join(x.tmp, "l2"))
			x.alternates(r, "# a comment\n\n\""+l2+"\\057objects\"\n")
			return r
		}},
		// After the closing quote git skips one byte, whatever it is,
		// and reads the next path from there.
		{"path after a quoted one", RemoteIsLocal, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			x.alternates(r, "\""+filepath.Join(x.bare, "objects")+"\"X"+filepath.Join(x.clone, ".git", "objects")+"\n")
			return r
		}},
		// A quoted path git cannot unquote is read as it is: a relative
		// path, quotes and all, that does not exist.
		{"badly quoted", RemoteUnresolved, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			x.alternates(r, "\""+filepath.Join(x.clone, ".git", "objects")+"\\q\"\n")
			return r
		}},
		// An alternate that does not exist cannot be told: it may be a
		// workspace that is already gone.
		{"missing alternate", RemoteUnresolved, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			x.alternates(r, filepath.Join(x.tmp, "gone", "objects")+"\n")
			return r
		}},
		// The remote's own objects directory is a symlink into the
		// workspace.
		{"objects directory", RemoteIsLocal, func(x *removal) string {
			r := filepath.Join(x.tmp, "r.git")
			x.git(x.tmp, "clone", "-q", "--bare", x.clone, r)
			if err := os.RemoveAll(filepath.Join(r, "objects")); err != nil { // under x.tmp, made just above
				x.t.Fatal(err)
			}
			x.symlink(filepath.Join(x.clone, ".git", "objects"), filepath.Join(r, "objects"))
			return r
		}},
		// git reads alternates six levels deep: the sixth still leads to
		// the workspace.
		{"six levels deep", RemoteIsLocal, func(x *removal) string {
			r := x.clone
			for i := 0; i < 6; i++ {
				r = x.shared(r, "c"+strconv.Itoa(i)+".git")
			}
			return r
		}},
		// A link inside the workspace on the way to objects outside the
		// root breaks when the workspace is moved: an alternate, the
		// objects directory, or the alternates file itself.
		{"alternate through a link in the workspace", RemoteIsLocal, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			x.alternates(r, x.symlink(x.objectsCopy(), filepath.Join(x.clone, ".git", "lnk"))+"\n")
			return r
		}},
		{"objects directory through a link in the workspace", RemoteIsLocal, func(x *removal) string {
			r := filepath.Join(x.tmp, "r.git")
			x.git(x.tmp, "clone", "-q", "--bare", x.clone, r)
			if err := os.RemoveAll(filepath.Join(r, "objects")); err != nil { // under x.tmp, made just above
				x.t.Fatal(err)
			}
			x.symlink(x.symlink(x.objectsCopy(), filepath.Join(x.clone, ".git", "lnk")), filepath.Join(r, "objects"))
			return r
		}},
		{"alternates file through a link in the workspace", RemoteIsLocal, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			file := filepath.Join(x.clone, ".git", "alt")
			os.WriteFile(file, []byte(x.objectsCopy()+"\n"), 0o600)
			alternates := filepath.Join(r, "objects", "info", "alternates")
			os.Remove(alternates) // under x.tmp, written by shared
			x.symlink(file, alternates)
			return r
		}},
		// git takes only a directory as an alternate, and does not go up
		// from a file.
		{"alternate that is a file", RemoteUnresolved, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			f := filepath.Join(x.tmp, "afile")
			os.WriteFile(f, nil, 0o600)
			x.alternates(r, f+"\n")
			return r
		}},
		{"dot-dot after a file", RemoteUnresolved, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			f := filepath.Join(x.tmp, "afile")
			os.WriteFile(f, nil, 0o600)
			x.alternates(r, f+"/../remote/repo.git/objects\n")
			return r
		}},
		// git goes depth first and skips what it has seen: b is reached
		// through a1..a5 at the sixth level, where its alternates are not
		// read, and the direct entry for b is then skipped. What b's
		// alternates hold is never served.
		{"depth first, as git", RemoteUnresolved, func(x *removal) string {
			r := x.shared(x.clone, "r.git")
			b := x.bareRepo("b.git")
			x.alternates(b, filepath.Join(x.bare, "objects")+"\n")
			next := b
			for i := 5; i >= 1; i-- {
				a := x.bareRepo("a" + strconv.Itoa(i) + ".git")
				x.alternates(a, filepath.Join(next, "objects")+"\n")
				next = a
			}
			x.alternates(r, filepath.Join(next, "objects")+"\n"+filepath.Join(b, "objects")+"\n")
			return r
		}},
		// git reads alternates six levels deep and ignores the rest.
		{"deeper than git reads", RemoteUnresolved, func(x *removal) string {
			r := x.clone
			for i := 0; i < 7; i++ {
				r = x.shared(r, "c"+strconv.Itoa(i)+".git")
			}
			return r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newRemoval(t)
			x.commit(x.clone, "w") // on no remote but the one below
			x.git(x.clone, "remote", "set-url", "origin", tc.remote(x))
			wantRefusal(t, x.check(), tc.reason, "")
		})
	}
}

// Alternates outside the root, a comment naming the workspace, and a loop
// between two of the remote's alternates: the remote counts.
func TestRemoteWithAlternatesOutsideTheRootCounts(t *testing.T) {
	x := newRemoval(t)
	r := x.shared(x.bare, "r.git")
	a := x.bareRepo("a.git")
	b := x.bareRepo("b.git")
	x.alternates(r, filepath.Join(a, "objects")+"\n# "+filepath.Join(x.clone, ".git", "objects")+"\n")
	x.alternates(a, filepath.Join(x.bare, "objects")+"\n"+filepath.Join(b, "objects")+"\n")
	x.alternates(b, filepath.Join(a, "objects")+"\n")
	x.git(x.clone, "remote", "set-url", "origin", r)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// git follows alternates six levels deep: a chain that long to a
// repository outside the root counts.
func TestRemoteWithSixLevelsOfAlternatesCounts(t *testing.T) {
	x := newRemoval(t)
	r := x.bare
	for i := 0; i < 6; i++ {
		r = x.shared(r, "c"+strconv.Itoa(i)+".git")
	}
	x.git(x.clone, "remote", "set-url", "origin", r)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// shared is a bare repository at <tmp>/<name>, outside the root, whose
// main names src's HEAD and whose alternates name only src's objects. It
// is made by hand, not by git clone --shared: that would also copy src's
// own alternates, and newer git refuses to clone from a chain deeper than
// it reads.
func (x *removal) shared(src, name string) string {
	x.t.Helper()
	dst := x.bareRepo(name)
	objects := filepath.Join(src, ".git", "objects")
	if _, err := os.Stat(objects); err != nil {
		objects = filepath.Join(src, "objects")
	}
	x.alternates(dst, objects+"\n")
	head := ""
	if b, err := os.ReadFile(filepath.Join(src, "refs", "heads", "main")); err == nil {
		head = strings.TrimSpace(string(b)) // one made here
	} else {
		head = strings.TrimSpace(x.git(src, "rev-parse", "HEAD"))
	}
	if err := os.WriteFile(filepath.Join(dst, "refs", "heads", "main"), []byte(head+"\n"), 0o600); err != nil {
		x.t.Fatal(err)
	}
	return dst
}

// bareRepo is an empty bare repository at <tmp>/<name>.
func (x *removal) bareRepo(name string) string {
	x.t.Helper()
	r := filepath.Join(x.tmp, name)
	x.git(x.tmp, "init", "-q", "--bare", "-b", "main", r)
	return r
}

// objectsCopy is a copy of the workspace's objects at <tmp>/objects-copy,
// outside the root.
func (x *removal) objectsCopy() string {
	x.t.Helper()
	dst := filepath.Join(x.tmp, "objects-copy")
	if err := os.CopyFS(dst, os.DirFS(filepath.Join(x.clone, ".git", "objects"))); err != nil {
		x.t.Fatal(err)
	}
	return dst
}

func (x *removal) alternates(repo, content string) {
	x.t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "objects", "info", "alternates"), []byte(content), 0o600); err != nil {
		x.t.Fatal(err)
	}
}

// A remote outside the root can keep its objects in the workspace through
// a link below its objects directory: git reads pack/ and the fan-out
// directories through links. The workspace has a commit only there.
func TestRefuseRemoteWithObjectsLinkedIntoTheWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason Reason
		remote func(x *removal) string
	}{
		{"pack directory", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			x.repack()
			os.Remove(filepath.Join(r, "objects", "pack")) // empty, made by git init under x.tmp
			x.symlink(filepath.Join(x.clone, ".git", "objects", "pack"), filepath.Join(r, "objects", "pack"))
			return r
		}},
		{"pack file", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			x.repack()
			for _, f := range x.packFiles() {
				x.symlink(f, filepath.Join(r, "objects", "pack", filepath.Base(f)))
			}
			return r
		}},
		{"fan-out directory", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			dir, _ := x.looseHead()
			x.symlink(dir, filepath.Join(r, "objects", filepath.Base(dir)))
			return r
		}},
		{"loose object", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			dir, file := x.looseHead()
			x.symlink(filepath.Join(dir, file), filepath.Join(r, "objects", filepath.Base(dir), file))
			return r
		}},
		// The remote's alternate, outside the root, has the link.
		{"in an alternate", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			alt := x.bareRepo("alt.git")
			x.alternates(r, filepath.Join(alt, "objects")+"\n")
			dir, _ := x.looseHead()
			x.symlink(dir, filepath.Join(alt, "objects", filepath.Base(dir)))
			return r
		}},
		// pack/ is a link outside the root, and a file in what it leads
		// to is a link into the workspace.
		{"through a linked pack directory", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			x.repack()
			outside := filepath.Join(x.tmp, "pack-outside")
			os.Mkdir(outside, 0o700)
			for _, f := range x.packFiles() {
				x.symlink(f, filepath.Join(outside, filepath.Base(f)))
			}
			os.Remove(filepath.Join(r, "objects", "pack"))
			x.symlink(outside, filepath.Join(r, "objects", "pack"))
			return r
		}},
		// Every fan-out directory and pack/ link to one directory outside
		// the root, which has the workspace's pack files: looked at from
		// a fan-out directory first, it is still looked at as pack/.
		{"pack and fan-out directories leading to one place", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			x.repack()
			shared := filepath.Join(x.tmp, "shared")
			for _, f := range x.packFiles() {
				x.symlink(f, filepath.Join(shared, filepath.Base(f)))
			}
			for i := 0; i < 256; i++ {
				x.symlink(shared, filepath.Join(r, "objects", fmt.Sprintf("%02x", i)))
			}
			os.Remove(filepath.Join(r, "objects", "pack"))
			x.symlink(shared, filepath.Join(r, "objects", "pack"))
			return r
		}},
		// A multi-pack-index may name a pack below pack/: a link there
		// does not count either.
		{"below pack", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			x.repack()
			for _, f := range x.packFiles() {
				x.symlink(f, filepath.Join(r, "objects", "pack", "sub", filepath.Base(f)))
			}
			return r
		}},
		// info/commit-graphs is a link outside the root, and a file in
		// what it leads to is a link into the workspace.
		{"through a linked commit-graphs directory", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			graph := filepath.Join(x.clone, ".git", "objects", "info", "graph")
			os.WriteFile(graph, nil, 0o600)
			outside := filepath.Join(x.tmp, "graphs-outside")
			x.symlink(graph, filepath.Join(outside, "graph-x.graph"))
			x.symlink(outside, filepath.Join(r, "objects", "info", "commit-graphs"))
			return r
		}},
		// info/ holds the commit-graph, and its chain in commit-graphs/.
		{"commit-graph chain", RemoteIsLocal, func(x *removal) string {
			r := x.namingRemote("r.git")
			graph := filepath.Join(x.clone, ".git", "objects", "info", "graph")
			os.WriteFile(graph, nil, 0o600)
			x.symlink(graph, filepath.Join(r, "objects", "info", "commit-graphs", "graph-x.graph"))
			return r
		}},
		// A link that cannot be resolved cannot be told.
		{"dangling link", RemoteUnresolved, func(x *removal) string {
			r := x.namingRemote("r.git")
			dir, file := x.looseHead()
			os.Mkdir(filepath.Join(r, "objects", filepath.Base(dir)), 0o700)
			x.symlink(filepath.Join(x.tmp, "gone"), filepath.Join(r, "objects", filepath.Base(dir), file))
			return r
		}},
		{"too many entries", RemoteUnresolved, func(x *removal) string {
			r := x.namingRemote("r.git")
			for i := 0; i < 3; i++ {
				os.WriteFile(filepath.Join(r, "objects", "pack", "f"+strconv.Itoa(i)), nil, 0o600)
			}
			x.r.objectLimit = 2
			return r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newRemoval(t)
			x.commit(x.clone, "w") // on no remote but the one below
			x.git(x.clone, "remote", "set-url", "origin", tc.remote(x))
			wantRefusal(t, x.check(), tc.reason, "")
		})
	}
}

// The remote's objects are only in a pack outside the root, which its
// pack/ links to. Links into the workspace where git does not read are
// left alone: an upper-case fan-out directory, a name git does not use
// in objects/, a link in a fan-out directory with a name no loose object
// has, and one in a hex-named directory below a fan-out directory. A link
// loop below pack/ is looked at once. The remote counts.
func TestRemoteWithObjectsLinkedOutsideTheRootCounts(t *testing.T) {
	x := newRemoval(t)
	outside := filepath.Join(x.tmp, "outside.git")
	x.git(x.tmp, "clone", "-q", "--bare", "--no-local", x.bare, outside)
	x.git(outside, "repack", "-q", "-a", "-d")
	r := x.namingRemote("r.git")
	objects := filepath.Join(r, "objects")
	os.Remove(filepath.Join(objects, "pack")) // empty, made by git init under x.tmp
	x.symlink(filepath.Join(outside, "objects", "pack"), filepath.Join(objects, "pack"))
	x.git(r, "cat-file", "-e", "main^{commit}")                       // git reads it through the link
	x.symlink(".", filepath.Join(outside, "objects", "pack", "loop")) // looked at once
	ws := filepath.Join(x.clone, ".git", "objects")
	x.symlink(ws, filepath.Join(objects, "AB"))
	x.symlink(ws, filepath.Join(objects, "unused"))
	x.symlink(ws, filepath.Join(objects, "ab", "sub"))
	x.symlink(ws, filepath.Join(objects, "ab", "cd", "ef"))
	x.git(x.clone, "remote", "set-url", "origin", r)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// namingRemote is an empty bare repository at <tmp>/<name> whose main names
// the workspace's HEAD: it has the ref but none of the objects.
func (x *removal) namingRemote(name string) string {
	x.t.Helper()
	r := x.bareRepo(name)
	head := strings.TrimSpace(x.git(x.clone, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(r, "refs", "heads", "main"), []byte(head+"\n"), 0o600); err != nil {
		x.t.Fatal(err)
	}
	return r
}

// repack packs the workspace's objects.
func (x *removal) repack() {
	x.t.Helper()
	x.git(x.clone, "repack", "-q", "-a", "-d")
}

// packFiles are the files of the workspace's packs.
func (x *removal) packFiles() []string {
	x.t.Helper()
	files, err := filepath.Glob(filepath.Join(x.clone, ".git", "objects", "pack", "pack-*"))
	if err != nil || len(files) == 0 {
		x.t.Fatalf("no pack files: %v", err)
	}
	return files
}

// looseHead is the fan-out directory and file name of the workspace's HEAD
// commit, a loose object.
func (x *removal) looseHead() (string, string) {
	x.t.Helper()
	head := strings.TrimSpace(x.git(x.clone, "rev-parse", "HEAD"))
	dir := filepath.Join(x.clone, ".git", "objects", head[:2])
	if _, err := os.Stat(filepath.Join(dir, head[2:])); err != nil {
		x.t.Fatal(err)
	}
	return dir, head[2:]
}

func TestRefuseRemoteRewrittenAgain(t *testing.T) {
	x := newRemoval(t)
	b := filepath.Join(x.root, Dir, "c", "s", "other", "b.git")
	x.git(x.tmp, "clone", "-q", "--bare", x.bare, b)
	first, second := filepath.Join(x.tmp, "first.git"), filepath.Join(x.tmp, "second.git")
	// The workspace's git rewrites first to second, once; the fetch would
	// rewrite second, an empty repository outside the root, to b.
	x.git(x.tmp, "init", "-q", "--bare", second)
	global := filepath.Join(x.tmp, "gitconfig")
	x.git(x.tmp, "config", "--file", global, "url."+second+".insteadOf", first)
	x.git(x.tmp, "config", "--file", global, "url."+b+".insteadOf", second)
	x.r.Maker.Environ = func() []string { return append(x.env(), "GIT_CONFIG_GLOBAL="+global) }
	x.git(x.clone, "remote", "set-url", "origin", first)
	wantRefusal(t, x.check(), RemoteUnresolved, "")

	// It is left out like any remote that does not count: another
	// remote with every commit lets the removal through.
	x.git(x.clone, "remote", "add", "backup", x.bare)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// git reads a relative path from the repository, not from where the check
// fetches. From the workspace, <tmp>/root/workspaces/c/s/k, the five ".."
// lead to <tmp>; from the scratch repository, <root>/state/removal/<name>,
// they lead out of it, where nothing is.
func TestRemoteByRelativePathCounts(t *testing.T) {
	x := newRemoval(t)
	base := filepath.Base(x.tmp)
	x.git(x.tmp, "clone", "-q", "--bare", x.bare, filepath.Join(x.tmp, base, "rel.git"))
	x.git(x.clone, "remote", "set-url", "origin", "../../../../../"+base+"/rel.git")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
}

// dotDotLink is <tmp>/l/link, a symlink to <tmp>/nested.
func (x *removal) dotDotLink() string {
	nested := filepath.Join(x.tmp, "nested")
	os.Mkdir(nested, 0o700)
	return x.symlink(nested, filepath.Join(x.tmp, "l", "link"))
}

func TestRefuseRemoteUnderAHataoriRoot(t *testing.T) {
	x := newRemoval(t)
	mirror := filepath.Join(x.root, "mirrors", "repo.git")
	x.git(x.tmp, "clone", "-q", "--bare", x.bare, mirror)
	x.git(x.clone, "remote", "set-url", "origin", "file://"+mirror)
	wantRefusal(t, x.check(), RemoteInRoot, "")

	// git decodes the URL's path: %72 is "r", and the root is in it.
	x.git(x.clone, "remote", "set-url", "origin", "file://"+strings.Replace(mirror, "/root/mirrors/", "/%72oot/mirrors/", 1))
	wantRefusal(t, x.check(), RemoteInRoot, "")

	// Under another instance's root.
	x.git(x.clone, "remote", "set-url", "origin", x.bare)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	x.r.OtherRoots = []string{filepath.Dir(x.bare)}
	wantRefusal(t, x.check(), RemoteInRoot, "")
}

func TestRefuseProcessUsingTheDirectory(t *testing.T) {
	x := newRemoval(t)
	os.MkdirAll(filepath.Join(x.clone, "cache"), 0o700)
	x.r.Disposable = []string{"cache"}
	x.write("cache/f", "x\n")
	cmd := exec.Command("sleep", "60")
	cmd.Dir = filepath.Join(x.clone, "cache")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	wantRefusal(t, x.check(), InUse, "")
}

// Captured from lsof on a Linux process with PR_SET_DUMPABLE=0. The PID
// is replaced with 12345 and NUL bytes are written as \0 in the capture.
// The test substitutes its own PID, because a process that has exited is
// ignored on the last attempt and refusing at once needs one that exists.
func TestRefuseUnreadableLsofCapture(t *testing.T) {
	data, err := os.ReadFile("testdata/lsof-nondumpable-linux.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, noFD := range []bool{false, true} {
		t.Run(fmt.Sprintf("NOFD only=%v", noFD), func(t *testing.T) {
			x := newRemoval(t)
			pid := strconv.Itoa(os.Getpid())
			capture := strings.ReplaceAll(string(data), "12345", pid)
			if noFD {
				var lines []string
				for _, line := range strings.Split(capture, "\n") {
					if strings.HasPrefix(line, "p") || strings.HasPrefix(line, "fNOFD") {
						lines = append(lines, line)
					}
				}
				capture = strings.Join(lines, "\n") + "\n"
			}
			bin := filepath.Join(x.tmp, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\nprintf '"+capture+"'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
			err := x.check()
			wantRefusal(t, err, UnknownUse, "")
			if detail := err.(*Refusal).Detail; !strings.Contains(detail, "process "+pid+" ") || !strings.Contains(detail, "Permission denied") {
				t.Fatalf("refusal must explain the unreadable process: %s", detail)
			}
		})
	}
}

// A descriptor closing during lsof's scan invalidates that whole proof.
// A fresh, complete proof may succeed. When it vanishes in every attempt,
// the last one reads it again from procfs: a descriptor that still does not
// exist holds nothing. A permission-denied process that exists refuses at
// once; one that has exited (a PID no process can have) is ignored on the
// last attempt.
func TestRetryProcessProofAfterADescriptorVanishes(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux procfs descriptor captures")
	}
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, capture, calls string
		pid                  string // replaces 12345 in the nondumpable capture; "" is this process
		refuse               bool
		wantCalls            int
	}{
		{"before", "lsof-vanished-descriptor-linux.txt", "1", "", false, 4},
		{"after", "lsof-vanished-descriptor-linux.txt", "2", "", false, 4},
		{"every before", "lsof-vanished-descriptor-linux.txt", "1|3|5", "", false, 6},
		{"every after", "lsof-vanished-descriptor-linux.txt", "2|4|6", "", false, 6},
		{"permission denied", "lsof-nondumpable-linux.txt", "1", "", true, 2},
		{"exited process", "lsof-nondumpable-linux.txt", "1|3|5", "4194304", false, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newRemoval(t)
			data, err := os.ReadFile(filepath.Join("testdata", tc.capture))
			if err != nil {
				t.Fatal(err)
			}
			pid := "12345"
			if tc.capture == "lsof-vanished-descriptor-linux.txt" {
				// The last attempt reads the descriptor again from this host's
				// procfs. Name a process that cannot exist, so that the result
				// does not depend on the host: Linux PIDs are below
				// PID_MAX_LIMIT, at most 4194304.
				data = bytes.ReplaceAll(data, []byte("12345"), []byte("4194304"))
			}
			if tc.capture == "lsof-nondumpable-linux.txt" {
				pid = tc.pid
				if pid == "" {
					pid = strconv.Itoa(os.Getpid())
				}
				data = bytes.ReplaceAll(data, []byte("12345"), []byte(pid))
			}
			capture := filepath.Join(x.tmp, "capture")
			if err := os.WriteFile(capture, bytes.ReplaceAll(data, []byte(`\0`), []byte{0}), 0o600); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(x.tmp, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(x.tmp, "calls")
			script := "#!/bin/sh\necho >>'" + calls + "'\ncase $(wc -l <'" + calls + "') in\n" +
				tc.calls + ") cat '" + capture + "';;\nesac\nexec '" + lsof + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
			err = x.check()
			if tc.refuse {
				wantRefusal(t, err, UnknownUse, "")
				if detail := err.(*Refusal).Detail; !strings.Contains(detail, "process "+pid) {
					t.Fatal(detail)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if got := bytes.Count(data, []byte{'\n'}); got != tc.wantCalls {
				t.Fatalf("lsof called %d times, want %d", got, tc.wantCalls)
			}
		})
	}
}

// These are synthetic policy inputs, not captured lsof output or a
// reproduction of a CI failure. FD and type values deliberately vary.
func TestSyntheticExecutableLookupEligibility(t *testing.T) {
	base := openFile{pid: "12345", fd: "synthetic", kind: "unknown", name: "/proc/12345/exe (readlink: No such file or directory)"}
	for _, tc := range []struct {
		name, pid, thread, path string
		eligible                bool
	}{
		{"exact", "12345", "", base.name, true},
		{"zero", "0", "", "/proc/0/exe (readlink: No such file or directory)", false},
		{"leading zero", "012345", "", "/proc/012345/exe (readlink: No such file or directory)", false},
		{"plus", "+12345", "", "/proc/+12345/exe (readlink: No such file or directory)", false},
		{"negative", "-1", "", "/proc/-1/exe (readlink: No such file or directory)", false},
		{"invalid", "invalid", "", "/proc/invalid/exe (readlink: No such file or directory)", false},
		{"empty", "", "", "/proc//exe (readlink: No such file or directory)", false},
		{"overflow", "18446744073709551616", "", "/proc/18446744073709551616/exe (readlink: No such file or directory)", false},
		{"mismatch", "12345", "", "/proc/54321/exe (readlink: No such file or directory)", false},
		{"thread context", "12345", "23456", base.name, false},
		{"task path", "12345", "23456", "/proc/12345/task/23456/exe (readlink: No such file or directory)", false},
		{"permission", "12345", "", "/proc/12345/exe (readlink: Permission denied)", false},
		{"other errno", "12345", "", "/proc/12345/exe (readlink: No such process)", false},
		{"other path", "12345", "", "/proc/12345/cwd (readlink: No such file or directory)", false},
		{"suffix", "12345", "", base.name + " extra", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, fd := range []string{"synthetic", "txt", "NOFD", "8", ""} {
				f := base
				f.pid, f.thread, f.name, f.fd = tc.pid, tc.thread, tc.path, fd
				if got, want := f.vanished(), tc.eligible && runtime.GOOS == "linux"; got != want {
					t.Fatalf("fd %q: eligibility %v, want %v", fd, got, want)
				}
			}
		})
	}
}

type syntheticProcessProof struct {
	Top, Calls, FaultCalls, Scenario string
	PID, Thread, FD, Kind, Name      string
	// ScenarioCalls, if set, are the calls that report the scenario's
	// records instead of FaultCalls.
	ScenarioCalls string
}

// A private test-binary subprocess models the policy boundary. It reads only
// its owning test process's proc entries to model the held-FD/thread markers.
// Every emitted record is synthetic, including deliberately unreadable ones.
func TestSyntheticProcessProofLsofHelper(t *testing.T) {
	config := os.Getenv("HATAORI_SYNTHETIC_PROCESS_PROOF")
	if config == "" {
		return
	}
	fail := func() { fmt.Fprintln(os.Stderr, "synthetic process-proof helper failed"); os.Exit(91) }
	if runtime.GOOS != "linux" || len(os.Args) < 4 || strings.Join(os.Args[len(os.Args)-3:], " ") != "-n -P -F0pKftDin" {
		fail()
	}
	b, err := os.ReadFile(config)
	if err != nil {
		fail()
	}
	var cfg syntheticProcessProof
	if json.Unmarshal(b, &cfg) != nil {
		fail()
	}
	previous, err := os.ReadFile(cfg.Calls)
	if err != nil && !os.IsNotExist(err) {
		fail()
	}
	call := bytes.Count(previous, []byte{'\n'}) + 1
	if call > 6 {
		fail()
	}
	f, err := os.OpenFile(cfg.Calls, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		fail()
	}
	if _, err = f.WriteString("call\n"); err != nil {
		fail()
	}
	if f.Close() != nil {
		fail()
	}
	active := slices.Contains(strings.Split(cfg.FaultCalls, ","), strconv.Itoa(call))
	scenario := active
	if cfg.ScenarioCalls != "" {
		scenario = slices.Contains(strings.Split(cfg.ScenarioCalls, ","), strconv.Itoa(call))
	}
	if (cfg.Scenario == "command failure before" && call == 1) || (cfg.Scenario == "command failure after" && call == 2) {
		fmt.Fprintln(os.Stderr, "synthetic lsof command failure")
		os.Exit(1)
	}
	parent := strconv.Itoa(os.Getppid())
	entries, err := os.ReadDir("/proc/" + parent + "/fd")
	if err != nil {
		fail()
	}
	held := ""
	for _, e := range entries {
		name, err := os.Readlink("/proc/" + parent + "/fd/" + e.Name())
		if err == nil && name == cfg.Top {
			if held != "" {
				fail()
			}
			held = e.Name()
		}
	}
	if held == "" {
		fail()
	}
	st, err := os.Stat(cfg.Top)
	if err != nil {
		fail()
	}
	id, _ := fileIDOf(st)
	tasks, err := os.ReadDir("/proc/" + parent + "/task")
	if err != nil {
		fail()
	}
	thread := ""
	for _, e := range tasks {
		if e.Name() != parent {
			thread = e.Name()
			break
		}
	}
	if thread == "" {
		fail()
	}
	var out strings.Builder
	process := func(pid, tid string) {
		fmt.Fprintf(&out, "p%s\x00", pid)
		if tid != "" {
			fmt.Fprintf(&out, "K%s\x00", tid)
		}
		out.WriteByte('\n')
	}
	file := func(fd, kind, dev, ino, name string) {
		fmt.Fprintf(&out, "f%s\x00", fd)
		for _, v := range []struct {
			k byte
			v string
		}{{'t', kind}, {'D', dev}, {'i', ino}, {'n', name}} {
			if v.v != "" {
				fmt.Fprintf(&out, "%c%s\x00", v.k, v.v)
			}
		}
		out.WriteByte('\n')
	}
	if active {
		// "{call}" lets each call report a different descriptor.
		n := strconv.Itoa(call)
		process(cfg.PID, cfg.Thread)
		file(strings.ReplaceAll(cfg.FD, "{call}", n), cfg.Kind, "", "", strings.ReplaceAll(cfg.Name, "{call}", n))
	}
	dev, ino := fmt.Sprintf("0x%x", id.dev), strconv.FormatUint(id.ino, 10)
	if active && cfg.Scenario == "mismatched inode" {
		ino = strconv.FormatUint(id.ino+1, 10)
	}
	if active && cfg.Scenario == "missing inode" {
		dev, ino = "", ""
	}
	if !(active && cfg.Scenario == "missing held FD") {
		process(parent, "")
		file(held, "DIR", dev, ino, cfg.Top)
	}
	if !(active && cfg.Scenario == "missing thread") {
		process(parent, thread)
		file(held, "DIR", dev, ino, cfg.Top)
	}
	if scenario && cfg.Scenario == "in use" {
		process("54321", "")
		file("cwd", "DIR", dev, ino, cfg.Top)
	}
	if scenario && cfg.Scenario == "in use file" {
		process(cfg.PID, "")
		file("9", "REG", dev, ino, cfg.Top+"/file")
	}
	if scenario && cfg.Scenario == "unidentified file" {
		process("54321", "")
		file("9", "REG", "", "", "/synthetic/outside")
	}
	if _, err := os.Stdout.WriteString(out.String()); err != nil {
		os.Exit(92)
	}
	os.Exit(0)
}

func TestSyntheticExecutableLookupProof(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("synthetic Linux procfs policy")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	eligible := openFile{pid: "12345", fd: "synthetic", kind: "unknown", name: "/proc/12345/exe (readlink: No such file or directory)"}
	for _, tc := range []struct {
		name, calls, scenario string
		fault                 openFile
		reason                Reason
		detail                string
		wantCalls             int
	}{
		{"before", "1", "", eligible, "", "", 4},
		{"after", "2", "", eligible, "", "", 4},
		{"persistent before", "1,3,5", "", eligible, UnknownUse, "lsof cannot inspect", 6},
		{"persistent after", "2,4,6", "", eligible, UnknownUse, "lsof cannot inspect", 6},
		{"NOFD gate", "1", "", openFile{pid: "12345", fd: "NOFD", name: eligible.name}, "", "", 4},
		{"in use before", "1", "in use", eligible, InUse, "", 2},
		{"in use after", "2", "in use", eligible, InUse, "", 2},
		{"missing held FD", "1", "missing held FD", eligible, UnknownUse, "does not report the workspace", 2},
		{"missing held FD after", "2", "missing held FD", eligible, UnknownUse, "does not report the workspace", 2},
		{"missing thread", "1", "missing thread", eligible, UnknownUse, "each thread", 2},
		{"missing inode", "1", "missing inode", eligible, UnknownUse, "which file it is that this check holds open", 2},
		{"mismatched inode", "1", "mismatched inode", eligible, UnknownUse, "which file it is that this check holds open", 2},
		{"unidentified file", "1", "unidentified file", eligible, UnknownUse, "does not say which file", 2},
		{"command failure before", "1", "command failure before", eligible, UnknownUse, "synthetic lsof command failure", 1},
		{"command failure after", "1", "command failure after", eligible, UnknownUse, "synthetic lsof command failure", 2},
		{"known type gate", "1", "", openFile{pid: "12345", fd: "txt", kind: "REG", name: eligible.name}, UnknownUse, "does not say which file", 2},
		{"thread context", "1", "", openFile{pid: "12345", thread: "23456", fd: "txt", kind: "unknown", name: eligible.name}, UnknownUse, "lsof cannot inspect", 2},
		{"permission", "1", "", openFile{pid: "12345", fd: "txt", kind: "unknown", name: "/proc/12345/exe (readlink: Permission denied)"}, UnknownUse, "Permission denied", 2},
		{"other errno", "1", "", openFile{pid: "12345", fd: "txt", kind: "unknown", name: "/proc/12345/exe (readlink: No such process)"}, UnknownUse, "No such process", 2},
		{"other path", "1", "", openFile{pid: "12345", fd: "txt", kind: "unknown", name: "/proc/12345/cwd (readlink: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"thread exe", "1", "", openFile{pid: "12345", thread: "23456", fd: "txt", kind: "unknown", name: "/proc/12345/task/23456/exe (readlink: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"mismatch", "1", "", openFile{pid: "54321", fd: "txt", kind: "unknown", name: eligible.name}, UnknownUse, "lsof cannot inspect", 2},
		{"noncanonical", "1", "", openFile{pid: "012345", fd: "txt", kind: "unknown", name: "/proc/012345/exe (readlink: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"zero", "1", "", openFile{pid: "0", fd: "txt", kind: "unknown", name: "/proc/0/exe (readlink: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"invalid", "1", "", openFile{pid: "invalid", fd: "txt", kind: "unknown", name: "/proc/invalid/exe (readlink: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		// A descriptor that closed between lsof's readlink and its stat.
		{"stat closed before", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file (stat: No such file or directory)"}, "", "", 4},
		{"stat closed after", "2", "", openFile{pid: "12345", thread: "23456", fd: "8", kind: "unknown", name: "socket (stat: No such file or directory)"}, "", "", 4},
		{"lstat closed before", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file lstat: No such file or directory) (stat: No such file or directory)"}, "", "", 4},
		{"stat permission", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file (stat: Permission denied)"}, UnknownUse, "stat: Permission denied", 2},
		{"stat other errno", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file (stat: Input/output error)"}, UnknownUse, "Input/output error", 2},
		{"lstat permission", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file lstat: Permission denied) (stat: No such file or directory)"}, UnknownUse, "lstat: Permission denied", 2},
		{"lstat other errno", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file lstat: Input/output error) (stat: No such file or directory)"}, UnknownUse, "Input/output error", 2},
		{"stat after readlink error", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/proc/12345/fd/8 (readlink: Permission denied) (stat: No such file or directory)"}, UnknownUse, "readlink: Permission denied", 2},
		{"stat twice", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file (stat: Permission denied) (stat: No such file or directory)"}, UnknownUse, "stat: Permission denied", 2},
		{"stat without target", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: " (stat: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"stat suffix", "1", "", openFile{pid: "12345", fd: "8", kind: "unknown", name: "/synthetic/file (stat: No such file or directory) extra"}, UnknownUse, "lsof cannot inspect", 2},
		{"stat cwd", "1", "", openFile{pid: "12345", fd: "cwd", kind: "unknown", name: "/synthetic/dir (stat: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"stat txt", "1", "", openFile{pid: "12345", fd: "txt", kind: "unknown", name: "/synthetic/file (stat: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"stat mem", "1", "", openFile{pid: "12345", fd: "mem", kind: "unknown", name: "/synthetic/file (stat: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
		{"stat NOFD", "1", "", openFile{pid: "12345", fd: "NOFD", kind: "unknown", name: "/synthetic/file (stat: No such file or directory)"}, UnknownUse, "lsof cannot inspect", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			top := filepath.Join(tmp, "workspace")
			bin := filepath.Join(tmp, "bin")
			for _, d := range []string{top, bin} {
				if err := os.Mkdir(d, 0700); err != nil {
					t.Fatal(err)
				}
			}
			cfg := syntheticProcessProof{Top: top, Calls: filepath.Join(tmp, "calls"), FaultCalls: tc.calls, Scenario: tc.scenario, PID: tc.fault.pid, Thread: tc.fault.thread, FD: tc.fault.fd, Kind: tc.fault.kind, Name: tc.fault.name}
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(tmp, "synthetic-policy.json")
			if err := os.WriteFile(config, data, 0600); err != nil {
				t.Fatal(err)
			}
			quoted := "'" + strings.ReplaceAll(exe, "'", "'\\''") + "'"
			script := "#!/bin/sh\nexec " + quoted + " -test.run=^TestSyntheticProcessProofLsofHelper$ -- \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
			t.Setenv("HATAORI_SYNTHETIC_PROCESS_PROOF", config)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err = (&checker{ctx: ctx, top: top}).processes()
			if tc.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				wantRefusal(t, err, tc.reason, "")
				if !strings.Contains(err.(*Refusal).Detail, tc.detail) {
					t.Fatalf("wrong refusal: %v", err)
				}
			}
			calls, err := os.ReadFile(cfg.Calls)
			if err != nil {
				t.Fatal(err)
			}
			if got := bytes.Count(calls, []byte{'\n'}); got != tc.wantCalls {
				t.Fatalf("lsof calls %d, want %d", got, tc.wantCalls)
			}
		})
	}
}

func TestRefuseProcessWhoseFilesCannotBeRead(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("PR_SET_DUMPABLE is Linux only")
	}
	for _, inside := range []bool{true, false} {
		t.Run(fmt.Sprintf("inside=%v", inside), func(t *testing.T) {
			x := newRemoval(t)
			if err := x.check(); err != nil {
				t.Fatalf("before the unreadable process: %v", err)
			}
			dir := x.clone
			if !inside {
				dir = x.tmp
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "python3", "-c", `
import ctypes, os, sys, time
assert ctypes.CDLL(None).prctl(4, 0) == 0
os.chdir(sys.argv[1])
print("ready", flush=True)
time.sleep(60)
`, dir)
			cmd.Dir = "/"
			cmd.Stderr = os.Stderr
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cmd.Process.Kill(); cmd.Wait() }()
			if ready, err := bufio.NewReader(out).ReadString('\n'); err != nil || ready != "ready\n" {
				t.Fatalf("process readiness: %q, %v", ready, err)
			}
			pid := strconv.Itoa(cmd.Process.Pid)
			if _, err := os.Readlink("/proc/" + pid + "/cwd"); err == nil {
				t.Skip("this environment can inspect the nondumpable process")
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatal(err)
			}
			to, err := x.r.Remove(ctx, x.clone)
			wantRefusal(t, err, UnknownUse, "")
			if detail := err.(*Refusal).Detail; !strings.Contains(detail, "process "+pid+" ") || !strings.Contains(detail, "Permission denied") {
				t.Fatalf("refusal must identify the unreadable process and why: %s", detail)
			}
			if to != "" {
				t.Fatalf("refused removal returned a trash path: %s", to)
			}
			if _, err := os.Stat(x.clone); err != nil {
				t.Fatalf("refused workspace must remain: %v", err)
			}
			if _, err := os.Stat(filepath.Join(x.root, TrashDir)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("refused removal must not create trash: %v", err)
			}
		})
	}
}

// lsof writes a byte that is not printable in its locale as \xNN, and a
// backslash as two.
func TestRefuseProcessUsingAWorkspaceWhosePathLsofEscapes(t *testing.T) {
	for _, tc := range []struct{ root, locale string }{
		{"ルート", ""}, {"ルート", "C"}, {"ルート", "C.UTF-8"},
		{`back\slash`, "C"}, {`back\slash`, "C.UTF-8"},
		{`\xe3\\`, "C"}, {"ü\xfe", "C.UTF-8"}, {"a  b ", "C"},
	} {
		t.Run(fmt.Sprintf("%q in %q", tc.root, tc.locale), func(t *testing.T) {
			if runtime.GOOS == "darwin" && !utf8.ValidString(tc.root) {
				t.Skip("the file system takes UTF-8 names only")
			}
			t.Setenv("LC_ALL", tc.locale) // as the daemon was started with
			if tc.locale == "" {
				t.Setenv("LANG", "")
				t.Setenv("LC_CTYPE", "")
			}
			x := newRemovalIn(t, tc.root)
			if err := x.check(); err != nil {
				t.Fatalf("clean, pushed, unused: %v", err)
			}
			cmd := exec.Command("sleep", "60")
			cmd.Dir = x.clone
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			stop := func() { cmd.Process.Kill(); cmd.Wait() }
			t.Cleanup(stop)
			wantRefusal(t, x.check(), InUse, "")
			stop()

			f, err := os.Open(filepath.Join(x.clone, "a"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			wantRefusal(t, x.check(), InUse, "")

			if runtime.GOOS != "linux" {
				return
			}
			m, err := syscall.Mmap(int(f.Fd()), 0, 1, syscall.PROT_READ, syscall.MAP_SHARED)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Munmap(m)
			f.Close()
			wantRefusal(t, x.check(), InUse, "")
		})
	}
}

// The check holds the workspace open itself while it asks lsof. Another
// descriptor of the same process is a use like any other.
func TestRefuseWorkspaceTheDaemonHoldsOpen(t *testing.T) {
	x := newRemoval(t)
	f, err := os.Open(x.clone)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	wantRefusal(t, x.check(), InUse, "")
}

// On Linux a thread may have a working directory and open files that the
// first thread of its process has not.
func TestRefuseThreadUsingTheWorkspace(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("lsof is asked for threads on Linux only")
	}
	const unshareFS, unshareFiles = "unshare(0x200)", "unshare(0x400)"
	const chdir, open = "os.chdir(sys.argv[1])", "os.open(sys.argv[1], os.O_RDONLY)"
	x := newRemoval(t)
	for name, tc := range map[string]struct{ thread, first, ends string }{
		"its own working directory":                 {unshareFS + "; " + chdir, "", "False"},
		"its own open file":                         {unshareFiles + "; " + open, "", "False"},
		"working directory, the first thread ended": {chdir, "c.syscall(int(sys.argv[2]), 0)", "True"},
		"open file, the first thread ended":         {open, "c.syscall(int(sys.argv[2]), 0)", "True"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("python3", "-c", `
import ctypes, os, sys, threading, time
c = ctypes.CDLL(None)
there = threading.Event()
def say(what):
  print(what, flush=True)
def unshare(flags):
  if c.unshare(flags) != 0:
    say("unshare is denied")
    os._exit(1)
def f():
  try:
    `+tc.thread+`
  except BaseException as e:
    say(repr(e))
    os._exit(1)
  there.set()
  time.sleep(60)
threading.Thread(target=f, daemon=True).start()
there.wait()
def said():
  while `+tc.ends+` and open("/proc/self/stat").read().rpartition(")")[2].split()[0] != "Z":
    time.sleep(0.01)
  say("there")
threading.Thread(target=said, daemon=True).start()
`+tc.first+`
time.sleep(60)`, x.clone, strconv.Itoa(syscall.SYS_EXIT))
			cmd.Dir = "/"
			cmd.Stderr = os.Stderr
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Skip(err)
			}
			defer func() { cmd.Process.Kill(); cmd.Wait() }()
			said, _ := bufio.NewReader(out).ReadString('\n')
			if said == "unshare is denied\n" {
				t.Skip(said)
			}
			if said != "there\n" {
				t.Fatalf("the process says %q", said)
			}
			err = x.check()
			wantRefusal(t, err, InUse, "")
			if d := err.(*Refusal).Detail; !strings.Contains(d, ", thread ") {
				t.Fatal(d)
			}
		})
	}
	if err := x.check(); err != nil {
		t.Fatalf("no thread uses it: %v", err)
	}
}

// An lsof that does not list threads does not say what they use.
func TestRefuseWhenLsofDoesNotReportThreads(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("lsof is asked for threads on Linux only")
	}
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		t.Fatal(err)
	}
	for drop, drops := range map[string]bool{"p[^\\0]*\\0K": true, "p[0-9]*\\0(?!K)": true, "never": false} {
		x := newRemoval(t)
		bin := filepath.Join(x.tmp, "bin")
		os.Mkdir(bin, 0o700)
		// A process set and the files that follow it.
		script := "#!/bin/sh\n'" + lsof + "' \"$@\" | perl -ne '$drop = /^" + drop + "/ if /^p/; print unless $drop'\n"
		if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		path := os.Getenv("PATH")
		t.Setenv("PATH", bin+string(filepath.ListSeparator)+path)
		if err := x.check(); drops {
			wantRefusal(t, err, UnknownUse, "")
		} else if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", path)
	}
}

// Nor is another process's descriptor the check's own, whatever its number.
func TestRefuseProcessHoldingTheWorkspaceWithTheSameDescriptor(t *testing.T) {
	x := newRemoval(t)
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	held, err := os.Open(x.clone)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "60")
	cmd.Dir = "/"
	for fd := 3; fd < int(held.Fd()); fd++ {
		cmd.ExtraFiles = append(cmd.ExtraFiles, null)
	}
	cmd.ExtraFiles = append(cmd.ExtraFiles, held)
	err = cmd.Start()
	held.Close() // the check's own gets this number
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	wantRefusal(t, x.check(), InUse, "")
}

// A bind mount shows the workspace under another path, also in a mount
// namespace of its own, as a container has.
func TestRefuseProcessUsingTheWorkspaceThroughABindMount(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("no bind mounts")
	}
	for name, tc := range map[string]struct{ of, script string }{
		"the workspace":            {".", "cd $at"},
		"a directory below":        {".", "cd $at/cache/deep"},
		"a file below":             {".", "exec 3<$at/cache/deep/f"},
		"a file of its repository": {".", "exec 3<$at/.git/HEAD"},
		"a mount of a directory":   {"cache", "exec 3<$at/deep/f"},
		"a file with two names":    {".", "exec 3<$at/cache/deep/two"},
		"directories it makes":     {".", "cd $at/cache; echo there; while :; do mkdir d; cd d; sleep 0.05; done"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			os.MkdirAll(filepath.Join(x.clone, "cache", "deep"), 0o700)
			x.r.Disposable = []string{"cache"}
			x.write("cache/deep/f", "x\n")
			x.write("cache/deep/one", "x\n")
			if err := os.Link(filepath.Join(x.clone, "cache/deep/one"), filepath.Join(x.clone, "cache/deep/two")); err != nil {
				t.Fatal(err)
			}
			if err := x.check(); err != nil {
				t.Fatal(err)
			}
			at := t.TempDir()
			cmd := exec.Command("unshare", "-Urm", "sh", "-ec", `at=$1; mount --bind "$2" "$at"; echo mounted; `+tc.script+`; echo there; exec sleep 60`, "sh", at, filepath.Join(x.clone, tc.of))
			cmd.Dir = "/"
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Skip(err)
			}
			t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
			r := bufio.NewReader(out)
			if said, _ := r.ReadString('\n'); said != "mounted\n" {
				t.Skip("no bind mount can be made here")
			}
			if said, _ := r.ReadString('\n'); said != "there\n" {
				t.Fatalf("the process that uses the mount says %q", said)
			}
			wantRefusal(t, x.check(), InUse, "")
		})
	}
}

// The same where no bind mount can be made: the real lsof, which names the
// workspace's directory cache as one elsewhere.
func TestRefuseProcessWhoseFilesLsofNamesElsewhere(t *testing.T) {
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		t.Fatal(err)
	}
	x := newRemoval(t)
	cache := filepath.Join(x.clone, "cache")
	os.MkdirAll(cache, 0o700)
	x.r.Disposable = []string{"cache"}
	x.write("cache/one", "x\n")
	link := func(from, to string) {
		if err := os.Link(filepath.Join(cache, from), to); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(x.tmp, "bin")
	os.Mkdir(bin, 0o700)
	script := "#!/bin/sh\n'" + lsof + "' \"$@\" | perl -pe 's#\\0n\\Q" + cache + "\\E#\\0n/elsewhere#g'\n"
	if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	if err := x.check(); err != nil {
		t.Fatalf("clean, pushed, unused: %v", err)
	}
	use := func(p string) func() {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		return func() { f.Close() }
	}

	stop := use(cache)
	wantRefusal(t, x.check(), InUse, "")
	stop()
	stop = use(filepath.Join(cache, "one"))
	err = x.check()
	wantRefusal(t, err, InUse, "")
	if d := err.(*Refusal).Detail; !strings.HasSuffix(d, " uses /elsewhere/one, which is cache/one") {
		t.Fatal(d)
	}
	stop()
	// Two names, both in the workspace.
	link("one", filepath.Join(cache, "two"))
	stop = use(filepath.Join(cache, "two"))
	wantRefusal(t, x.check(), InUse, "")
	stop()
	// One of three names is elsewhere: the file may be open under that one.
	link("one", filepath.Join(x.tmp, "three"))
	stop = use(filepath.Join(x.tmp, "three"))
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	stop()
}

// lsof is asked before and after the workspace is read, and what it reports
// once refuses.
func TestRefuseUseThatLsofReportsOnce(t *testing.T) {
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		t.Fatal(err)
	}
	for _, elsewhere := range []bool{false, true} {
		for _, call := range []string{"1", "2"} {
			t.Run(fmt.Sprintf("in call %s elsewhere=%v", call, elsewhere), func(t *testing.T) {
				x := newRemoval(t)
				cache := filepath.Join(x.clone, "cache")
				os.MkdirAll(cache, 0o700)
				x.r.Disposable = []string{"cache"}
				f, err := os.Open(cache)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				to := cache
				if elsewhere {
					to = "/elsewhere"
				}
				bin := filepath.Join(x.tmp, "bin")
				os.Mkdir(bin, 0o700)
				script := "#!/bin/sh\necho >>'" + x.tmp + "/calls'; n=$(($(wc -l <'" + x.tmp + "/calls')))\n" +
					"[ $n = " + call + " ] && with=1 || with=0\n" +
					"'" + lsof + "' \"$@\" | perl -pe 's#\\0n\\Q" + cache + "\\E#\\0n" + to + "# and !'$with' and $_ = \"\"'\n"
				if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
				wantRefusal(t, x.check(), InUse, "")
			})
		}
	}
}

// An lsof that does not say which files they are answers only for the paths.
func TestRefuseWhenLsofDoesNotSayWhichFileItIs(t *testing.T) {
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"D", "i"} {
		for name, edit := range map[string]string{
			"none":                 `#\0` + field + `[^\0]*##`,
			"none for a file":      `#\0` + field + `[^\0]*(?=[^\n]*\0n[^\0]*/outside\0)##`,
			"that of another file": `#\0` + field + `[^\0]*#\0` + field + `1#`,
		} {
			t.Run(field+": "+name, func(t *testing.T) {
				x := newRemoval(t)
				outside := filepath.Join(x.tmp, "outside")
				f, err := os.Create(outside)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				bin := filepath.Join(x.tmp, "bin")
				os.Mkdir(bin, 0o700)
				script := "#!/bin/sh\n'" + lsof + "' \"$@\" | perl -pe 's" + edit + "'\n"
				if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
				wantRefusal(t, x.check(), UnknownUse, "")
			})
		}
	}
}

func TestRefuseWorkspaceWhosePathLsofCannotBeComparedWith(t *testing.T) {
	for _, root := range []string{"t\tab", "new\nline", "c\x01", "d\x7f"} {
		if name, ok := lsofName("/" + root + "/workspaces/7"); ok {
			t.Errorf("%q: %q", root, name)
		}
	}
	x := newRemovalIn(t, "t\tab")
	wantRefusal(t, x.check(), UnknownUse, "")
}

// An lsof that answers, but not what is asked, as BusyBox's does, or that
// does not see this process, says nothing about the others.
func TestRefuseWhenLsofDoesNotReportTheWorkspaceHeldOpen(t *testing.T) {
	for name, output := range map[string]string{
		"nothing":       ``,
		"busybox":       `1\t/bin/busybox\t0\t/dev/null\n`,
		"other process": `p1\0\nfcwd\0n/\0\n`,
	} {
		t.Run(name, func(t *testing.T) {
			x := newRemoval(t)
			bin := filepath.Join(x.tmp, "bin")
			os.Mkdir(bin, 0o700)
			if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\nprintf '"+output+"'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
			wantRefusal(t, x.check(), UnknownUse, "")
		})
	}
}

func TestRefuseGitError(t *testing.T) {
	x := newRemoval(t)
	// A directory that is not a repository: git fails to fetch from it.
	// Nothing at all there is RemoteUnresolved.
	notRepo := filepath.Join(x.tmp, "not-a-repository")
	os.Mkdir(notRepo, 0o700)
	x.git(x.clone, "remote", "set-url", "origin", notRepo)
	wantRefusal(t, x.check(), GitError, "")
}

func TestRefuseTimeout(t *testing.T) {
	x := newRemoval(t)
	// A git daemon that accepts and never answers.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	x.git(x.clone, "remote", "set-url", "origin", "git://"+l.Addr().String()+"/repo.git")
	x.r.Timeout = time.Second
	start := time.Now()
	wantRefusal(t, x.check(), Timeout, "")
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the check took %v", d)
	}
}

func TestRefuseUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	x := newRemoval(t)
	x.r.Disposable = []string{"cache"}
	dir := filepath.Join(x.clone, "cache")
	os.Mkdir(dir, 0o700)
	x.write("cache/f", "x\n")
	if err := x.check(); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	wantRefusal(t, x.check(), Unreadable, "")
}

func TestRefuseWhatIsNotAWorkspace(t *testing.T) {
	x := newRemoval(t)
	// A clean, pushed clone, removable but for where it is.
	outside := filepath.Join(x.tmp, "outside")
	x.git(x.tmp, "clone", "-q", x.bare, outside)
	for _, dir := range []string{outside, filepath.Join(x.root, Dir), x.root, filepath.Join(x.root, Dir, "c", "s", "missing")} {
		_, err := x.r.Remove(context.Background(), dir)
		wantRefusal(t, err, NotWorkspace, "")
	}
	link := filepath.Join(x.root, Dir, "c", "s", "link")
	if err := os.Symlink(x.clone, link); err != nil {
		t.Fatal(err)
	}
	_, err := x.r.Remove(context.Background(), link)
	wantRefusal(t, err, NotWorkspace, "")
}

// treeSnapshot is every path under dir with its mode and content, except
// under the skipped directories.
func treeSnapshot(t *testing.T, dir string, skip ...string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		for _, s := range skip {
			if p == s {
				return filepath.SkipDir
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		v := info.Mode().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			v += fmt.Sprintf(" %x", sha256.Sum256(data))
		} else if !info.IsDir() {
			v += " " + info.ModTime().String()
		}
		rel, _ := filepath.Rel(dir, p)
		files[rel] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRemoveMovesIntoTrashAndNothingElse(t *testing.T) {
	x := newRemoval(t)
	x.r.Disposable = []string{"*.log"}
	x.write("build.log", "x\n")
	sibling := filepath.Join(x.root, Dir, "c", "s", "sibling")
	x.git(x.tmp, "clone", "-q", x.bare, sibling)
	before := treeSnapshot(t, x.tmp, x.clone)
	inside := treeSnapshot(t, x.clone)
	st, _ := os.Lstat(x.clone)
	dev, ino, _ := identity(st)

	to, err := x.r.Remove(context.Background(), x.clone)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(to) != filepath.Join(x.root, TrashDir) {
		t.Fatalf("moved to %s", to)
	}
	if _, err := os.Lstat(x.clone); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the workspace is still there: %v", err)
	}
	st, err = os.Lstat(to)
	if err != nil {
		t.Fatal(err)
	}
	if d, i, _ := identity(st); d != dev || i != ino {
		t.Fatal("trash holds another directory, not the renamed one")
	}
	if got := treeSnapshot(t, to); fmt.Sprint(got) != fmt.Sprint(inside) {
		t.Fatal("the workspace's contents changed")
	}
	after := treeSnapshot(t, x.tmp, to, filepath.Join(x.root, scratchDir))
	// Only trash/ and the empty state/removal/ are new.
	delete(after, filepath.Join("root", TrashDir))
	delete(after, filepath.Join("root", scratchDir))
	delete(after, filepath.Join("root", "state"))
	if fmt.Sprint(after) != fmt.Sprint(before) {
		var diff []string
		for k, v := range after {
			if before[k] != v {
				diff = append(diff, "+"+k)
			}
		}
		for k, v := range before {
			if after[k] != v {
				diff = append(diff, "-"+k)
			}
		}
		sort.Strings(diff)
		t.Fatalf("something else changed: %v", diff)
	}
	if entries, _ := os.ReadDir(filepath.Join(x.root, scratchDir)); len(entries) != 0 {
		t.Fatalf("scratch repositories left: %v", entries)
	}
}

func TestRemoveRefusesAndLeavesTheWorkspace(t *testing.T) {
	x := newRemoval(t)
	x.write("b", "new\n")
	before := treeSnapshot(t, x.tmp, filepath.Join(x.root, scratchDir))
	_, err := x.r.Remove(context.Background(), x.clone)
	wantRefusal(t, err, Untracked, "")
	after := treeSnapshot(t, x.tmp, filepath.Join(x.root, scratchDir))
	delete(after, filepath.Join("root", scratchDir))
	delete(after, filepath.Join("root", "state"))
	if fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("a refused removal changed something")
	}
}

func TestPurgeDeletesOnlyOldTrash(t *testing.T) {
	tmp := t.TempDir()
	trash := filepath.Join(tmp, TrashDir)
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour).Format(trashStamp)
	recent := now.Add(-time.Hour).Format(trashStamp)
	for _, name := range []string{old + "-00000000-a", recent + "-00000000-b", "not-from-removal", "2026-c", "XXXXXXXXXXXXXXXX-d", old + "-backup", "20261399T000000Z-00000000-e", "pending-" + old + "-00000000-f"} {
		os.MkdirAll(filepath.Join(trash, name, "d"), 0o700)
		os.WriteFile(filepath.Join(trash, name, "d", "f"), []byte("x"), 0o600)
	}
	os.WriteFile(filepath.Join(tmp, "outside"), []byte("x"), 0o600)
	r := Remover{Maker: Maker{Root: tmp}, Now: func() time.Time { return now }}
	if _, err := r.Purge(); err == nil {
		t.Fatal("purge ran with no retention")
	}
	r.Retention = 24 * time.Hour
	purged, err := r.Purge()
	if err != nil {
		t.Fatal(err)
	}
	if len(purged) != 1 || filepath.Base(purged[0]) != old+"-00000000-a" {
		t.Fatalf("purged %v", purged)
	}
	var left []string
	entries, _ := os.ReadDir(trash)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if want := []string{"2026-c", old + "-backup", recent + "-00000000-b", "20261399T000000Z-00000000-e", "XXXXXXXXXXXXXXXX-d", "not-from-removal", "pending-" + old + "-00000000-f"}; fmt.Sprint(left) != fmt.Sprint(want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	if _, err := os.Stat(filepath.Join(tmp, "outside")); err != nil {
		t.Fatal(err)
	}
}

// The purge takes a name only as Remove writes it: what Segment gives for
// every base name a directory can have, short, escaped, dots only or too
// long and hashed, and nothing else.
func TestTrashNameIsWhatRemoveWrites(t *testing.T) {
	prefix := "20000101T000000Z-0123abcd-"
	segments := []string{"...", "k", "a b", "%", "%zz", "ü", strings.Repeat("x", 200), strings.Repeat("é", 50), strings.Repeat("x", 255), strings.Repeat(".", 255)}
	for n := 30; n <= 90; n++ { // the cut at 40 bytes falls at each place of an escape
		segments = append(segments, strings.Repeat("a", n%3)+strings.Repeat(" ", n), strings.Repeat(".", n))
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	const bytes = "aZ09_-.% \x01\xff\xc3\xa9"
	for range 5000 {
		b := make([]byte, 1+rnd.IntN(120))
		for i := range b {
			b[i] = bytes[rnd.IntN(len(bytes))]
		}
		if s := string(b); s != "." && s != ".." {
			segments = append(segments, s)
		}
	}
	for _, seg := range segments {
		if name := prefix + Segment(seg); !trashName(name) {
			t.Errorf("%q, the name Remove gives for %q, is not taken", name, seg)
		}
	}
	hash := "%abcdef0123456789abcdef01" // "%ab" is no escape Segment writes
	for _, tail := range []string{"%zz", "a%", "%2", "%2e", "%%", "a%g0", "x%ab", "%a", "a/b", "",
		"%41", "a%2D", ".", "..", "a%2E", // escapes Segment does not write, dots it escapes
		"abc" + hash, strings.Repeat("a", 39) + hash, strings.Repeat("a", 41) + hash, // a cut that is not at 40
		strings.Repeat("a", 37) + "%41" + hash, strings.Repeat("a", 38) + "%g" + hash, "%2E.%2E" + strings.Repeat("a", 33) + hash,
		strings.Repeat("a", 40) + "%abcdef0123456789ABCDEF01",
		strings.Repeat("%2E", 13) + "%" + strings.Repeat("0", 24), // the hash of no input of dots
		// What Segment gives for no base name: empty, ".", "..", NUL, '/'.
		Segment(""), Segment("."), Segment(".."), Segment("a\x00"), Segment("a/b"),
		strings.Repeat("a", 37) + "%00" + hash, strings.Repeat("a", 37) + "%2F" + hash} {
		if trashName(prefix + tail) {
			t.Errorf("%q, which Remove does not write, is taken", prefix+tail)
		}
	}
}

// A name has its time in whole seconds, rounded down, so an entry is kept
// for a second longer than the retention from that time.
func TestPurgeKeepsAnEntryWithinTheSecondOfItsName(t *testing.T) {
	tmp := t.TempDir()
	name := "20000101T000000Z-00000000-a"
	os.MkdirAll(filepath.Join(tmp, TrashDir, name), 0o700)
	at := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	r := Remover{Maker: Maker{Root: tmp}, Retention: time.Hour, Now: func() time.Time { return at.Add(time.Hour + 500*time.Millisecond) }}
	if purged, err := r.Purge(); err != nil || len(purged) != 0 {
		t.Fatalf("purged %v, %v within the second of the name", purged, err)
	}
	r.Now = func() time.Time { return at.Add(time.Hour + 1001*time.Millisecond) }
	if purged, err := r.Purge(); err != nil || len(purged) != 1 {
		t.Fatalf("purged %v, %v after it", purged, err)
	}
}

// An entry the purge cannot delete is named in the error, and the old
// entries listed after it are still deleted. Two cannot be deleted, so
// that the error names both whatever order the directory lists them in.
func TestPurgeGoesOnPastAnEntryItCannotDelete(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a directory's mode does not keep root from deleting in it")
	}
	tmp := t.TempDir()
	trash := filepath.Join(tmp, TrashDir)
	for _, name := range []string{"a", "b", "c", "d"} {
		p := filepath.Join(trash, "20000101T000000Z-00000000-"+name, "d")
		os.MkdirAll(p, 0o700)
		os.WriteFile(filepath.Join(p, "f"), []byte("x"), 0o600)
	}
	var stuck []string
	for _, name := range []string{"b", "d"} {
		p := filepath.Join(trash, "20000101T000000Z-00000000-"+name, "d")
		if err := os.Chmod(p, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(p, 0o700) })
		stuck = append(stuck, p)
	}
	r := Remover{Maker: Maker{Root: tmp}, Retention: time.Hour}
	purged, err := r.Purge()
	if err == nil || !strings.Contains(err.Error(), "20000101T000000Z-00000000-b") || !strings.Contains(err.Error(), "20000101T000000Z-00000000-d") {
		t.Fatalf("purge with two entries it cannot delete: %v", err)
	}
	var names []string
	for _, p := range purged {
		names = append(names, filepath.Base(p))
	}
	sort.Strings(names)
	if fmt.Sprint(names) != "[20000101T000000Z-00000000-a 20000101T000000Z-00000000-c]" {
		t.Fatalf("purged %v", names)
	}
	for _, p := range stuck {
		if _, err := os.Lstat(filepath.Join(p, "f")); err != nil {
			t.Fatal(err)
		}
	}
}

// A trash/ that is a link leads out of the root: nothing is moved there,
// and nothing there is purged.
func TestTrashThatIsALinkIsRefused(t *testing.T) {
	x := newRemoval(t)
	elsewhere := filepath.Join(x.tmp, "elsewhere")
	old := filepath.Join(elsewhere, "20200101T000000Z-00000000-x")
	os.MkdirAll(old, 0o700)
	if err := os.Symlink(elsewhere, filepath.Join(x.root, TrashDir)); err != nil {
		t.Fatal(err)
	}
	_, err := x.r.Remove(context.Background(), x.clone)
	wantRefusal(t, err, NotWorkspace, "")
	if _, err := os.Lstat(x.clone); err != nil {
		t.Fatal(err)
	}
	x.r.Retention = time.Hour
	if _, err := x.r.Purge(); err == nil {
		t.Fatal("purge followed the link")
	}
	if _, err := os.Lstat(old); err != nil {
		t.Fatal(err)
	}
}
