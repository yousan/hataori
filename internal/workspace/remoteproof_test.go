package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// These repositories are disposable synthetic fixtures. Corrupt only the
// remote; the workspace must retain every object needed to recover its work.
func TestRemoteProofRequiresIndependentObjects(t *testing.T) {
	for _, missing := range []string{"commit", "tree", "blob", "ancestor tree", "ancestor blob", "template commit", "none"} {
		t.Run(missing, func(t *testing.T) {
			x := newRemoval(t)
			x.commit(x.clone, "unique")
			ancestor := x.git(x.clone, "rev-parse", "HEAD")
			x.git(x.clone, "rm", "-q", "unique")
			x.git(x.clone, "commit", "-q", "-m", "remove unique")
			x.commit(x.clone, "later")
			head := x.git(x.clone, "rev-parse", "HEAD")
			var absent string
			if missing == "commit" || missing == "template commit" {
				// Advertise an object never sent to the remote at all.
				absent = head
				if err := os.WriteFile(filepath.Join(x.bare, "refs", "heads", "main"), []byte(head+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				x.git(x.clone, "push", "-q", "origin", "main")
				rev := map[string]string{
					"tree": "HEAD^{tree}", "blob": "HEAD:later",
					"ancestor tree": ancestor + "^{tree}", "ancestor blob": ancestor + ":unique",
				}[missing]
				if rev != "" {
					absent = x.git(x.clone, "rev-parse", rev)
					// The small push leaves loose objects; require that the
					// selected object exists before removing this fixture copy.
					if err := os.Remove(filepath.Join(x.bare, "objects", absent[:2], absent[2:])); err != nil {
						t.Fatal(err)
					}
				}
			}
			if absent != "" {
				x.git(x.clone, "cat-file", "-e", absent)
				cmd := exec.Command("git", "--git-dir", x.bare, "cat-file", "-e", absent)
				cmd.Env = x.env()
				if out, err := cmd.CombinedOutput(); err == nil {
					t.Fatalf("remote still owns the missing object: %s", out)
				}
			}
			// A separate empty fetch is the fixture's oracle, independent of
			// the removal implementation and of the workspace's object store.
			probe := filepath.Join(x.tmp, "independent.git")
			x.git(x.tmp, "init", "-q", "--bare", "--template=", probe)
			cmd := exec.Command("git", "--git-dir", probe, "fetch", "--quiet", "--no-tags", "--", x.bare, "+refs/*:refs/checked/*")
			cmd.Env = x.env()
			out, err := cmd.CombinedOutput()
			if (err == nil) != (missing == "none") {
				t.Fatalf("independent fetch: %v\n%s", err, out)
			}
			if missing == "none" {
				x.git(x.tmp, "--git-dir", probe, "fsck", "--full", "--no-reflogs")
			}
			if missing == "template commit" {
				// Even a configured init template cannot supply workspace
				// objects to the verifier. Inherited ODB overrides are unsafe
				// for the same reason and must remain stripped by gitEnv.
				template := filepath.Join(x.tmp, "template")
				info := filepath.Join(template, "objects", "info")
				if err := os.MkdirAll(info, 0o700); err != nil {
					t.Fatal(err)
				}
				objects := filepath.Join(x.clone, ".git", "objects")
				if err := os.WriteFile(filepath.Join(info, "alternates"), []byte(objects+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				x.r.Maker.Environ = func() []string {
					return append(x.env(), "GIT_TEMPLATE_DIR="+template,
						"GIT_OBJECT_DIRECTORY="+objects, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+objects)
				}
			}

			c := &checker{r: x.r, ctx: context.Background(), top: x.clone, root: x.root}
			rp := repo{dir: x.clone}
			g, err := c.open(rp)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.files(g, rp); err != nil {
				t.Fatal(err)
			}
			if c.noTree != "" {
				defer os.Remove(c.noTree)
			}
			err = c.commits(g, rp)
			if missing == "none" {
				if err != nil {
					t.Fatalf("complete remote refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted a remote missing a reachable object that independent fetch refused")
			}

			before := treeSnapshot(t, x.clone)
			st, err := os.Lstat(x.clone)
			if err != nil {
				t.Fatal(err)
			}
			to, err := x.r.Remove(context.Background(), x.clone)
			wantRefusal(t, err, GitError, "")
			if to != "" {
				t.Fatalf("refused workspace moved to %s", to)
			}
			after, err := os.Lstat(x.clone)
			if err != nil || !os.SameFile(st, after) {
				t.Fatalf("workspace was moved or replaced: %v", err)
			}
			if got := treeSnapshot(t, x.clone); fmt.Sprint(got) != fmt.Sprint(before) {
				t.Fatal("refused removal changed workspace contents")
			}
			if _, err := os.Lstat(filepath.Join(x.root, TrashDir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refusal reached trash creation: %v", err)
			}
		})
	}
}
