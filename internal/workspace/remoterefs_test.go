package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These fixtures exercise commit proof without process inspection or removal.
// Only the synthetic clone is renamed to demonstrate lost ref reachability.
func TestRemoteReferenceIndependence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		path      string
		dependent bool
		through   bool
		fileURL   bool
	}{
		{name: "loose", path: "refs/heads/main", dependent: true},
		{name: "refs-directory", path: "refs", dependent: true},
		{name: "heads-directory", path: "refs/heads", dependent: true},
		{name: "packed", path: "packed-refs", dependent: true},
		{name: "through-workspace", path: "refs/heads/main", dependent: true, through: true},
		{name: "file-url", path: "refs/heads/main", dependent: true, fileURL: true},
		{name: "independent"},
		{name: "independent-loose-link", path: "refs/heads/main"},
		{name: "independent-refs-link", path: "refs"},
		{name: "independent-packed-link", path: "packed-refs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newRemoval(t)
			x.commit(x.clone, "retained-work")
			x.git(x.clone, "push", "origin", "main")
			tip := strings.TrimSpace(x.git(x.clone, "rev-parse", "HEAD"))
			if tc.path == "packed-refs" {
				x.git(x.bare, "pack-refs", "--all", "--prune")
			}
			if tc.path != "" {
				ref := filepath.Join(x.bare, tc.path)
				target := filepath.Join(x.tmp, "reference-storage")
				if tc.dependent && !tc.through {
					target = filepath.Join(x.clone, "reference-storage")
				}
				if err := os.Rename(ref, target); err != nil {
					t.Fatal(err)
				}
				if tc.through {
					bridge := filepath.Join(x.clone, "reference-bridge")
					if err := os.Symlink(target, bridge); err != nil {
						t.Fatal(err)
					}
					target = bridge
				}
				if err := os.Symlink(target, ref); err != nil {
					t.Fatal(err)
				}
			}
			if tc.fileURL {
				x.git(x.clone, "remote", "set-url", "origin", "file://"+x.bare)
			}
			if got := strings.TrimSpace(x.git(x.bare, "rev-parse", "refs/heads/main")); got != tip {
				t.Fatalf("remote tip = %q, want %q", got, tip)
			}
			if _, err := os.Lstat(filepath.Join(x.bare, "objects", "info", "alternates")); !os.IsNotExist(err) {
				t.Fatalf("remote objects use alternates: %v", err)
			}
			objects := strings.Fields(x.git(x.clone, "rev-list", "--objects", "--no-object-names", "HEAD"))
			for _, object := range objects {
				x.git(x.bare, "cat-file", "-e", object)
			}
			c := remoteReferenceChecker(x)
			rp := repo{dir: x.clone}
			g, err := c.open(rp)
			if err != nil {
				t.Fatal(err)
			}
			proofErr := c.commits(g, rp)
			// Establish the reference dependence even when proof refuses it.
			// All paths here belong to this test's temporary fixture.
			if err := os.Rename(x.clone, x.clone+"-moved"); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("git", "-C", x.bare, "rev-list", "--all")
			cmd.Env = x.env()
			reachable, reachErr := cmd.CombinedOutput()
			retained := strings.Contains(string(reachable), tip)
			if tc.dependent {
				if retained {
					t.Fatal("fixture still retains the new tip after the synthetic move")
				}
				var refusal *Refusal
				if !errors.As(proofErr, &refusal) || refusal.Reason != RemoteIsLocal {
					t.Fatalf("dependent refs: proof = %v, want %s; independent objects verified=%d; reachability error=%v", proofErr, RemoteIsLocal, len(objects), reachErr)
				}
			} else if proofErr != nil || reachErr != nil || !retained {
				t.Fatalf("independent remote: proof=%v, reachability=%v, retained=%v", proofErr, reachErr, retained)
			}
		})
	}
}

func remoteReferenceChecker(x *removal) *checker {
	return &checker{r: x.r, ctx: context.Background(), top: x.clone, root: x.root,
		trees: map[string]bool{x.clone: true}, gitDirs: map[string]bool{filepath.Join(x.clone, ".git"): true}}
}

func TestRemoteReferenceProofBounds(t *testing.T) {
	x := newRemoval(t)
	c := remoteReferenceChecker(x)
	refs := filepath.Join(x.bare, "refs")
	budget := 0
	if reason, err := c.remoteReferencePath(refs, true, 0, &budget, map[string]bool{}); reason != "" || err == nil {
		t.Fatalf("entry bound: reason=%s, err=%v", reason, err)
	}
	budget = remoteRefEntryLimit
	if reason, err := c.remoteReferencePath(refs, true, remoteRefDepthLimit+1, &budget, map[string]bool{}); reason != "" || err == nil {
		t.Fatalf("depth bound: reason=%s, err=%v", reason, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.ctx = ctx
	cancel()
	if _, err := c.remoteReferences([]string{x.bare}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestRemoteReferenceUnresolved(t *testing.T) {
	for _, path := range []string{"refs", "refs/heads/main", "packed-refs"} {
		t.Run(path, func(t *testing.T) {
			x := newRemoval(t)
			p := filepath.Join(x.bare, path)
			if _, err := os.Lstat(p); err == nil {
				if err := os.Rename(p, filepath.Join(x.tmp, "old-ref")); err != nil {
					t.Fatal(err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(x.tmp, "absent"), p); err != nil {
				t.Fatal(err)
			}
			if _, reason := remoteReferenceChecker(x).localRemote(x.bare, x.clone); reason != RemoteUnresolved {
				t.Fatalf("dangling reference path: %s", reason)
			}
		})
	}
}

// A non-bare remote's working tree is not reference storage, whatever its
// project files are called.
func TestRemoteWorkingTreeFilesAreNotReferences(t *testing.T) {
	x := newRemoval(t)
	x.commit(x.clone, "retained-work")
	x.git(x.clone, "push", "origin", "main")
	remote := filepath.Join(x.tmp, "non-bare")
	x.git(x.tmp, "clone", "-q", x.bare, remote)
	for _, name := range []string{"HEAD", "refs", "reftable", "packed-refs"} {
		if err := os.WriteFile(filepath.Join(remote, name), []byte("project file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, reason := remoteReferenceChecker(x).localRemote(remote, x.clone); reason != "" {
		t.Fatalf("non-bare remote with project files named like references: %s", reason)
	}
}

// A real reftable remote supplies the fixture layout, including tables.list
// and the table retaining the pushed tip. No table bytes are invented here.
func remoteReftableFixture(t *testing.T) (*removal, string) {
	t.Helper()
	x := newRemoval(t)
	bare := filepath.Join(x.tmp, "reftable.git")
	cmd := exec.Command("git", "init", "--bare", "-q", "-b", "main", "--ref-format=reftable", bare)
	cmd.Env = x.env()
	if out, err := cmd.CombinedOutput(); err != nil {
		message := string(out)
		if strings.Contains(message, "unknown option") && strings.Contains(message, "ref-format") ||
			strings.Contains(message, "unknown ref storage format") && strings.Contains(message, "reftable") {
			t.Skipf("unsupported: Git cannot create reftable repositories: %s", out)
		}
		t.Fatalf("initialize reftable remote: %v: %s", err, out)
	}
	x.bare = bare
	x.git(x.clone, "remote", "set-url", "origin", bare)
	x.commit(x.clone, "reftable-retained-work")
	x.git(x.clone, "push", "origin", "main")
	x.git(bare, "pack-refs", "--all")
	if got := strings.TrimSpace(x.git(bare, "config", "--get", "extensions.refStorage")); got != "reftable" {
		t.Fatalf("fixture ref storage = %q", got)
	}
	list, err := os.ReadFile(filepath.Join(bare, "reftable", "tables.list"))
	if err != nil {
		t.Fatal(err)
	}
	tables := strings.Fields(string(list))
	if len(tables) != 1 {
		t.Fatalf("expected one compacted table retaining all refs, got %q", list)
	}
	return x, filepath.Join("reftable", tables[0])
}

func TestRemoteReftableReferenceIndependence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		path      string
		dependent bool
	}{
		{name: "dependent-directory", path: "reftable", dependent: true},
		{name: "dependent-list", path: "reftable/tables.list", dependent: true},
		{name: "dependent-table", path: "table", dependent: true},
		{name: "independent"},
		{name: "independent-directory-link", path: "reftable"},
		{name: "independent-list-link", path: "reftable/tables.list"},
		{name: "independent-table-link", path: "table"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, table := remoteReftableFixture(t)
			path := tc.path
			if path == "table" {
				path = table
			}
			if path != "" {
				ref := filepath.Join(x.bare, path)
				target := filepath.Join(x.tmp, "reftable-storage")
				if tc.dependent {
					target = filepath.Join(x.clone, "reftable-storage")
				}
				if err := os.Rename(ref, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, ref); err != nil {
					t.Fatal(err)
				}
			}
			tip := strings.TrimSpace(x.git(x.clone, "rev-parse", "HEAD"))
			if got := strings.TrimSpace(x.git(x.bare, "rev-parse", "refs/heads/main")); got != tip {
				t.Fatalf("remote tip = %q, want %q", got, tip)
			}
			if _, err := os.Lstat(filepath.Join(x.bare, "objects", "info", "alternates")); !os.IsNotExist(err) {
				t.Fatalf("remote objects use alternates: %v", err)
			}
			objects := strings.Fields(x.git(x.clone, "rev-list", "--objects", "--no-object-names", "HEAD"))
			for _, object := range objects {
				x.git(x.bare, "cat-file", "-e", object)
			}
			c := remoteReferenceChecker(x)
			rp := repo{dir: x.clone}
			g, err := c.open(rp)
			if err != nil {
				t.Fatal(err)
			}
			proofErr := c.commits(g, rp)
			if err := os.Rename(x.clone, x.clone+"-moved"); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("git", "-C", x.bare, "rev-list", "--all")
			cmd.Env = x.env()
			reachable, reachErr := cmd.CombinedOutput()
			retained := strings.Contains(string(reachable), tip)
			if tc.dependent {
				if retained {
					t.Fatal("fixture still retains the new tip after the synthetic move")
				}
				var refusal *Refusal
				if !errors.As(proofErr, &refusal) || refusal.Reason != RemoteIsLocal {
					t.Fatalf("dependent reftable: proof=%v, want %s; independent objects verified=%d; reachability error=%v", proofErr, RemoteIsLocal, len(objects), reachErr)
				}
			} else if proofErr != nil || reachErr != nil || !retained {
				t.Fatalf("independent reftable: proof=%v, reachability=%v, retained=%v", proofErr, reachErr, retained)
			}
		})
	}
}

// Exercise path independence even when Git lacks reftable support. These
// empty files test filesystem traversal only, not reftable parsing or fetch;
// TestRemoteReftableReferenceIndependence supplies that separate evidence.
func TestRemoteReftableStoragePaths(t *testing.T) {
	for _, path := range []string{"reftable", "reftable/tables.list", "reftable/table.ref"} {
		for _, dependent := range []bool{true, false} {
			name := "independent/" + path
			if dependent {
				name = "dependent/" + path
			}
			t.Run(name, func(t *testing.T) {
				x := newRemoval(t)
				if err := os.Mkdir(filepath.Join(x.bare, "reftable"), 0o700); err != nil {
					t.Fatal(err)
				}
				for _, file := range []string{"tables.list", "table.ref"} {
					if err := os.WriteFile(filepath.Join(x.bare, "reftable", file), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				p := filepath.Join(x.bare, path)
				target := filepath.Join(x.tmp, "reference-path")
				want := Reason("")
				if dependent {
					target = filepath.Join(x.clone, "reference-path")
					want = RemoteIsLocal
				}
				if err := os.Rename(p, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
				if _, reason := remoteReferenceChecker(x).localRemote(x.bare, x.clone); reason != want {
					t.Fatalf("reftable storage path: got %q, want %q", reason, want)
				}
			})
		}
	}
}
