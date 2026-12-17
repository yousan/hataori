package workspace

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// The injected copier observes the reflink route on any filesystem. The native
// ioctl is exercised separately when the test filesystem supports it.
func byteCopyForReflinkTest(dst, src string, mode os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode.Perm())
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func reflinkTestMaker(t *testing.T, f *repoFixture) Maker {
	t.Helper()
	return Maker{Root: t.TempDir(), Environ: f.env,
		BaseRemover:  func(m Maker) Remover { return Remover{Maker: m} },
		reflinkProbe: func(string) bool { return true }, reflinkCopy: byteCopyForReflinkTest}
}

func richReflinkRepo(t *testing.T) *repoFixture {
	t.Helper()
	f := newRepo(t)
	if err := os.Mkdir(filepath.Join(f.clone, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("dir/script", "#!/bin/sh\necho hello\n")
	if err := os.Chmod(filepath.Join(f.clone, "dir/script"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("binary", "\x00\x01\xff\r\n")
	if err := os.Symlink("../a", filepath.Join(f.clone, "dir/link")); err != nil {
		t.Fatal(err)
	}
	f.git(f.clone, "add", ".")
	head := f.git(f.clone, "rev-parse", "HEAD")
	f.git(f.clone, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
	f.git(f.clone, "commit", "-qm", "Add checkout file types")
	f.git(f.clone, "push", "-q", "origin", "main")
	return f
}

type checkoutEntry struct {
	Mode os.FileMode
	Data string
}

func checkoutContents(t *testing.T, dir string) map[string]checkoutEntry {
	t.Helper()
	entries := map[string]checkoutEntry{}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		if rel == ".git" {
			return filepath.SkipDir
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		item := checkoutEntry{Mode: info.Mode()}
		if info.Mode()&os.ModeSymlink != 0 {
			item.Data, err = os.Readlink(path)
		} else if !e.IsDir() {
			var data []byte
			data, err = os.ReadFile(path)
			item.Data = string(data)
		}
		entries[rel] = item
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func equalCheckouts(t *testing.T, f *repoFixture, got, want string) {
	t.Helper()
	for _, args := range [][]string{{"rev-parse", "HEAD"}, {"ls-files", "-s"}, {"symbolic-ref", "HEAD"}} {
		if a, b := f.git(got, args...), f.git(want, args...); a != b {
			t.Errorf("git %v differs: %q != %q", args, a, b)
		}
	}
	if got, want := checkoutContents(t, got), checkoutContents(t, want); !reflect.DeepEqual(got, want) {
		t.Errorf("checkout contents/modes differ: got %+v, want %+v", got, want)
	}
	if status := f.git(got, "status", "--porcelain"); status != "" {
		t.Errorf("workspace dirty: %s", status)
	}
}

func TestReflinkWorkspaceMatchesClone(t *testing.T) {
	f := richReflinkRepo(t)
	m := reflinkTestMaker(t, f)
	var copied []string
	m.reflinkCopy = func(dst, src string, mode os.FileMode) error {
		copied = append(copied, src)
		return byteCopyForReflinkTest(dst, src, mode)
	}
	var placement core.Placement
	got, err := m.Clone(context.Background(), 1, "file://"+f.bare, func(p core.Placement) error {
		placement = p
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(copied) != 4 || filepath.Base(copied[len(copied)-1]) != "index" {
		t.Fatalf("reflink route did not copy three files and index: %v", copied)
	}
	if !samePlacement(got, placement) {
		t.Fatal("publication changed device/inode")
	}
	want := filepath.Join(t.TempDir(), "normal")
	f.git(f.home, "clone", "-q", f.bare, want)
	equalCheckouts(t, f, got, want)
	if origin := f.git(got, "remote", "get-url", "origin"); origin != "file://"+f.bare {
		t.Fatalf("origin = %q", origin)
	}
	base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey("file://"+f.bare))
	before, _ := os.Stat(base)
	if _, err := m.Clone(context.Background(), 2, "file://"+f.bare, nil); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(base)
	if !os.SameFile(before, after) {
		t.Fatal("matching base was rebuilt")
	}
	// Mutating a workspace cannot mutate the shared source checkout.
	if err := os.WriteFile(filepath.Join(got, "a"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(base, "a")); string(data) != "one\ntwo\nthree\n" {
		t.Fatal("workspace write changed base")
	}
}

func TestReflinkStaleBaseUsesCheckout(t *testing.T) {
	f := newRepo(t)
	base := f.clone
	f.write("a", "new commit\n")
	f.git(base, "commit", "-qam", "Advance base")
	m := reflinkTestMaker(t, f)
	m.reflinkCopy = func(string, string, os.FileMode) error {
		t.Fatal("copier called for a mismatched commit")
		return nil
	}
	dst := filepath.Join(t.TempDir(), "clone")
	f.git(f.home, "clone", "-q", "--no-checkout", f.bare, dst)
	if err := m.finishCheckout(context.Background(), base, dst); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(t.TempDir(), "normal")
	f.git(f.home, "clone", "-q", f.bare, want)
	equalCheckouts(t, f, dst, want)
}

func TestReflinkUnsupportedKeepsClone(t *testing.T) {
	f := richReflinkRepo(t)
	m := reflinkTestMaker(t, f)
	m.reflinkProbe = func(string) bool { return false }
	m.reflinkCopy = func(string, string, os.FileMode) error {
		t.Fatal("copier called without reflink support")
		return nil
	}
	dst, err := m.Clone(context.Background(), 1, "file://"+f.bare, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(t.TempDir(), "normal")
	f.git(f.home, "clone", "-q", f.bare, want)
	equalCheckouts(t, f, dst, want)
	if _, err := os.Stat(filepath.Join(m.Root, checkoutBaseDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("base cache created without reflink: %v", err)
	}
}

func TestReflinkFailureNeverPublishes(t *testing.T) {
	for _, failAt := range []int{1, 2, 4} {
		t.Run(string(rune('0'+failAt)), func(t *testing.T) {
			f := richReflinkRepo(t)
			m := reflinkTestMaker(t, f)
			calls := 0
			failure := errors.New("injected partial reflink failure")
			m.reflinkCopy = func(dst, src string, mode os.FileMode) error {
				calls++
				if err := byteCopyForReflinkTest(dst, src, mode); err != nil {
					return err
				}
				if calls == failAt {
					return failure
				}
				return nil
			}
			placed := false
			_, err := m.Clone(context.Background(), 1, "file://"+f.bare, func(core.Placement) error { placed = true; return nil })
			if !errors.Is(err, failure) || placed {
				t.Fatalf("partial copy: placed=%v, err=%v", placed, err)
			}
			if entries, err := os.ReadDir(filepath.Join(m.Root, Dir)); err != nil && !errors.Is(err, os.ErrNotExist) || len(entries) != 0 {
				t.Fatalf("failed copy left published directories: %v, %v", entries, err)
			}
		})
	}
}

func TestReflinkBaseRefreshKeepsUnprovableCheckout(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	repo := "file://" + f.bare
	first, err := m.Clone(context.Background(), 1, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
	// Even unexpected user data in an obsolete base must be preserved.
	if err := os.WriteFile(filepath.Join(base, "untracked"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.write("a", "second commit\n")
	f.git(f.clone, "commit", "-qam", "Advance start commit")
	f.git(f.clone, "push", "-q", "origin", "main")
	second, err := m.Clone(context.Background(), 2, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.git(first, "rev-parse", "HEAD") == f.git(second, "rev-parse", "HEAD") {
		t.Fatal("new workspace did not advance")
	}
	equalCheckouts(t, f, second, f.clone)
	if data, _ := os.ReadFile(filepath.Join(base, "untracked")); string(data) != "keep" {
		t.Fatal("unprovable base data changed")
	}
	if f.git(base, "rev-parse", "HEAD") != f.git(first, "rev-parse", "HEAD") {
		t.Fatal("unprovable base was replaced")
	}
	if _, err := m.Clone(context.Background(), 3, repo, nil); err != nil {
		t.Fatal(err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(m.Root, cloneDir, "base-*")); len(leftovers) != 0 {
		t.Fatalf("failed refresh accumulated checkouts: %v", leftovers)
	}
}

func TestReflinkDirtyBaseUsesClone(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(map[bool]string{false: "modified", true: "assume unchanged"}[hidden], func(t *testing.T) {
			f := newRepo(t)
			m := reflinkTestMaker(t, f)
			repo := "file://" + f.bare
			if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
			if hidden {
				f.git(base, "update-index", "--assume-unchanged", "a")
			}
			if err := os.WriteFile(filepath.Join(base, "a"), []byte("keep my edit"), 0o600); err != nil {
				t.Fatal(err)
			}
			m.reflinkCopy = func(string, string, os.FileMode) error { t.Fatal("dirty base copied"); return nil }
			dst, err := m.Clone(context.Background(), 2, repo, nil)
			if err != nil {
				t.Fatal(err)
			}
			equalCheckouts(t, f, dst, f.clone)
			if data, _ := os.ReadFile(filepath.Join(base, "a")); string(data) != "keep my edit" {
				t.Fatal("dirty base overwritten")
			}
		})
	}
}

func TestNativeReflinkFile(t *testing.T) {
	dir := t.TempDir()
	if !probeReflink(dir) {
		t.Skip("filesystem has no native reflink support")
	}
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte(strings.Repeat("data", 4096)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyReflinkFile(dst, src, 0o755); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(src)
	got, _ := os.ReadFile(dst)
	if string(before) != string(got) {
		t.Fatal("native copy contents differ")
	}
	if err := os.WriteFile(dst, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(src)
	if string(before) != string(after) {
		t.Fatal("native copy did not isolate writes")
	}
}

func TestReflinkCheckoutConfigurationUsesClone(t *testing.T) {
	for _, config := range []string{"filter.custom.smudge", "core.hooksPath", "core.fsmonitor", "core.splitIndex", "init.templateDir"} {
		t.Run(config, func(t *testing.T) {
			f := newRepo(t)
			m := reflinkTestMaker(t, f)
			global := filepath.Join(f.home, "gitconfig")
			value := "false"
			if config == "filter.custom.smudge" {
				value = "cat"
			} else if config == "core.hooksPath" || config == "init.templateDir" {
				value = t.TempDir()
			}
			f.git(f.home, "config", "--file", global, config, value)
			m.Environ = func() []string { return append(f.env(), "GIT_CONFIG_GLOBAL="+global) }
			m.reflinkCopy = func(string, string, os.FileMode) error { t.Fatal("configured checkout used cache"); return nil }
			dst, err := m.Clone(context.Background(), 1, "file://"+f.bare, nil)
			if err != nil {
				t.Fatal(err)
			}
			equalCheckouts(t, f, dst, f.clone)
			if _, err := os.Stat(filepath.Join(m.Root, checkoutBaseDir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("configured checkout built a base: %v", err)
			}
		})
	}
}

func TestReflinkBaseRefreshRetiresCleanCheckout(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	repo := "file://" + f.bare
	first, err := m.Clone(context.Background(), 1, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	oldHead := f.git(first, "rev-parse", "HEAD")
	f.write("a", "second commit\n")
	f.git(f.clone, "commit", "-qam", "Advance start commit")
	f.git(f.clone, "push", "-q", "origin", "main")
	second, err := m.Clone(context.Background(), 2, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
	if f.git(base, "rev-parse", "HEAD") != f.git(second, "rev-parse", "HEAD") {
		t.Fatal("clean base did not refresh")
	}
	entries, err := os.ReadDir(filepath.Join(m.Root, TrashDir))
	if err != nil || len(entries) != 1 {
		t.Fatalf("old base not in ordinary trash: %v, %v", entries, err)
	}
	if f.git(filepath.Join(m.Root, TrashDir, entries[0].Name()), "rev-parse", "HEAD") != oldHead {
		t.Fatal("trash did not retain old base")
	}
	r := Remover{Maker: m, Retention: time.Second, Now: func() time.Time { return time.Now().Add(time.Hour) }}
	if _, err := r.Purge(); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(filepath.Join(m.Root, TrashDir))
	if err != nil || len(entries) != 0 {
		t.Fatalf("normal purge did not collect old base: %v, %v", entries, err)
	}
}

func TestReflinkBaseModesAndEmptyDirectoriesUseClone(t *testing.T) {
	for _, mutate := range []string{"mode", "directory"} {
		t.Run(mutate, func(t *testing.T) {
			f := newRepo(t)
			m := reflinkTestMaker(t, f)
			repo := "file://" + f.bare
			if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
			var err error
			if mutate == "mode" {
				err = os.Chmod(filepath.Join(base, "a"), 0o600)
			} else {
				err = os.Mkdir(filepath.Join(base, "empty"), 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
			m.reflinkCopy = func(string, string, os.FileMode) error { t.Fatal("changed base copied"); return nil }
			dst, err := m.Clone(context.Background(), 2, repo, nil)
			if err != nil {
				t.Fatal(err)
			}
			equalCheckouts(t, f, dst, f.clone)
		})
	}
}

func TestReflinkCheckoutConfigAndAttributesChanges(t *testing.T) {
	for _, setting := range []string{"autocrlf", "attributes", "default attributes", "attributes trailing space"} {
		t.Run(setting, func(t *testing.T) {
			f := newRepo(t)
			m := reflinkTestMaker(t, f)
			global := filepath.Join(f.home, "gitconfig")
			attrs := filepath.Join(f.home, "attributes")
			if setting == "attributes trailing space" {
				attrs += " "
			}
			if setting == "autocrlf" {
				f.git(f.home, "config", "--file", global, "core.autocrlf", "false")
			} else {
				if setting == "default attributes" {
					attrs = filepath.Join(f.home, ".config", "git", "attributes")
					if err := os.MkdirAll(filepath.Dir(attrs), 0o700); err != nil {
						t.Fatal(err)
					}
				} else {
					f.git(f.home, "config", "--file", global, "core.attributesFile", attrs)
				}
				if err := os.WriteFile(attrs, []byte("a text eol=lf\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			m.Environ = func() []string {
				return append(f.env(), "GIT_CONFIG_GLOBAL="+global, "XDG_CONFIG_HOME="+filepath.Join(f.home, ".config"))
			}
			repo := "file://" + f.bare
			if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
				t.Fatal(err)
			}
			if setting == "autocrlf" {
				f.git(f.home, "config", "--file", global, "core.autocrlf", "true")
			} else {
				if err := os.WriteFile(attrs, []byte("a text eol=crlf\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			dst, err := m.Clone(context.Background(), 2, repo, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(t.TempDir(), "normal")
			if _, err := m.checkoutGit(context.Background(), f.home, "clone", "-q", f.bare, want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(checkoutContents(t, dst), checkoutContents(t, want)) {
				t.Fatal("config/attribute change produced a different checkout")
			}
			if status, err := m.checkoutGit(context.Background(), dst, "status", "--porcelain"); err != nil || status != "" {
				t.Fatalf("workspace dirty: %q, %v", status, err)
			}
		})
	}
}

func TestReflinkBaseRefreshKeepsUnpushedRef(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	repo := "file://" + f.bare
	if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
	head := f.git(base, "rev-parse", "HEAD")
	tree := f.git(base, "rev-parse", "HEAD^{tree}")
	private := f.git(base, "commit-tree", tree, "-p", head, "-m", "Private commit")
	f.git(base, "update-ref", "refs/heads/private", private)
	f.write("a", "second commit\n")
	f.git(f.clone, "commit", "-qam", "Advance start commit")
	f.git(f.clone, "push", "-q", "origin", "main")
	if _, err := m.Clone(context.Background(), 2, repo, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.git(base, "rev-parse", "refs/heads/private"); got != private {
		t.Fatal("unproved private ref lost")
	}
	if got := f.git(base, "rev-parse", "HEAD"); got != head {
		t.Fatal("base with unpushed ref was replaced")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(m.Root, cloneDir, "base-*")); len(leftovers) != 0 {
		t.Fatalf("refused proof accumulated bases: %v", leftovers)
	}
}

func TestReflinkGitConfigEnvironmentUsesClone(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	hooks := filepath.Join(f.home, "hooks")
	if err := os.Mkdir(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	hook := "#!/bin/sh\nprintf '%s\\n' ran >> \"$HATAORI_TEST_CHECKOUT_HOOK\"\n"
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	global, empty, record := filepath.Join(f.home, "gitconfig"), filepath.Join(f.home, "empty"), filepath.Join(f.home, "hook-record")
	f.git(f.home, "config", "--file", global, "core.hooksPath", hooks)
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Git config honors GIT_CONFIG, whereas clone still reads global config.
	m.Environ = func() []string {
		return append(f.env(), "GIT_CONFIG_GLOBAL="+global, "GIT_CONFIG="+empty, "HATAORI_TEST_CHECKOUT_HOOK="+record)
	}
	m.reflinkCopy = func(string, string, os.FileMode) error { t.Fatal("GIT_CONFIG environment used cache"); return nil }
	if _, err := m.Clone(context.Background(), 1, "file://"+f.bare, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil || string(data) != "ran\n" {
		t.Fatalf("checkout hook should run exactly once: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(m.Root, checkoutBaseDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GIT_CONFIG environment created a base: %v", err)
	}
}

func TestReflinkRelativeAttributesUseClone(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	global := filepath.Join(f.home, "gitconfig")
	f.git(f.home, "config", "--file", global, "core.attributesFile", "../checkout-attrs")
	m.Environ = func() []string { return append(f.env(), "GIT_CONFIG_GLOBAL="+global) }
	m.reflinkCopy = func(string, string, os.FileMode) error { t.Fatal("relative attributes used cache"); return nil }
	dst, err := m.Clone(context.Background(), 1, "file://"+f.bare, nil)
	if err != nil {
		t.Fatal(err)
	}
	equalCheckouts(t, f, dst, f.clone)
	if _, err := os.Stat(filepath.Join(m.Root, checkoutBaseDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("relative attributes created a base: %v", err)
	}
}

func TestReflinkBaseRetirementKeepsOtherRootPolicy(t *testing.T) {
	for _, policy := range []string{"other root", "no policy", "authorization"} {
		t.Run(policy, func(t *testing.T) {
			f := newRepo(t)
			m := reflinkTestMaker(t, f)
			switch policy {
			case "other root":
				m.BaseRemover = func(m Maker) Remover { return Remover{Maker: m, OtherRoots: []string{filepath.Dir(f.bare)}} }
			case "no policy":
				m.BaseRemover = nil
			case "authorization":
				m.BaseRemover = func(m Maker) Remover {
					return Remover{Maker: m, AuthorizeProof: func(context.Context, string, string) error { return errors.New("proof not authorized") }}
				}
			}
			repo := "file://" + f.bare
			if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
			head := f.git(base, "rev-parse", "HEAD")
			f.write("a", "second commit\n")
			f.git(f.clone, "commit", "-qam", "Advance start commit")
			f.git(f.clone, "push", "-q", "origin", "main")
			if _, err := m.Clone(context.Background(), 2, repo, nil); err != nil {
				t.Fatal(err)
			}
			if got := f.git(base, "rev-parse", "HEAD"); got != head {
				t.Fatal("base retired without the complete configured policy")
			}
			if leftovers, _ := filepath.Glob(filepath.Join(m.Root, cloneDir, "base-*")); len(leftovers) != 0 {
				t.Fatalf("refused policy accumulated bases: %v", leftovers)
			}
		})
	}
}

func TestReflinkDefaultTemplateHooksUseOrdinaryClone(t *testing.T) {
	for _, existingBase := range []bool{false, true} {
		t.Run(map[bool]string{false: "first clone", true: "template changes"}[existingBase], func(t *testing.T) {
			f := newRepo(t)
			m := reflinkTestMaker(t, f)
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin, template := t.TempDir(), t.TempDir()
			hooks := filepath.Join(template, "hooks")
			if err := os.Mkdir(hooks, 0o700); err != nil {
				t.Fatal(err)
			}
			// Model a Git installation's default template without modifying it.
			shellQuote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
			wrapper := "#!/bin/sh\nfor argument in \"$@\"; do if [ \"$argument\" = clone ]; then export GIT_TEMPLATE_DIR=" + shellQuote(template) + "; break; fi; done\nexec " + shellQuote(realGit) + " \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			record := filepath.Join(f.home, "hook-record")
			m.Environ = func() []string {
				return append(f.env(), "HATAORI_TEST_GIT_TEMPLATE="+template, "HATAORI_TEST_REAL_GIT="+realGit, "HATAORI_TEST_CHECKOUT_HOOK="+record)
			}
			repo := "file://" + f.bare
			thread := int64(1)
			if existingBase {
				if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
					t.Fatal(err)
				}
				thread = 2
			}
			hook := "#!/bin/sh\nprintf '%s\n' \"$1\" >> \"$HATAORI_TEST_CHECKOUT_HOOK\"\nchmod 600 a\n"
			if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			m.reflinkCopy = func(string, string, os.FileMode) error {
				t.Fatal("active default checkout hook used copier")
				return nil
			}
			dst, err := m.Clone(context.Background(), control.ThreadID(thread), repo, nil)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(record)
			if err != nil || string(data) != strings.Repeat("0", 40)+"\n" {
				t.Fatalf("hook did not run once with clone arguments: %q, %v", data, err)
			}
			want := filepath.Join(t.TempDir(), "normal")
			if _, err := m.checkoutGit(context.Background(), f.home, "clone", "-q", f.bare, want); err != nil {
				t.Fatal(err)
			}
			equalCheckouts(t, f, dst, want)
		})
	}
}

func TestReflinkDefaultTemplateAttributesChanges(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, template := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(template, "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	attrs := filepath.Join(template, "info", "attributes")
	if err := os.WriteFile(attrs, []byte("a text eol=lf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shellQuote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	wrapper := "#!/bin/sh\nfor argument in \"$@\"; do if [ \"$argument\" = clone ]; then export GIT_TEMPLATE_DIR=" + shellQuote(template) + "; break; fi; done\nexec " + shellQuote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo := "file://" + f.bare
	if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attrs, []byte("a text eol=crlf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.reflinkCopy = func(string, string, os.FileMode) error {
		t.Fatal("changed template attributes used copier")
		return nil
	}
	dst, err := m.Clone(context.Background(), 2, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(t.TempDir(), "normal")
	f.git(f.home, "clone", "-q", f.bare, want)
	equalCheckouts(t, f, dst, want)
}

func TestReflinkSlowBaseProofLeavesTimeForClone(t *testing.T) {
	f := newRepo(t)
	m := reflinkTestMaker(t, f)
	repo := "file://" + f.bare
	if _, err := m.Clone(context.Background(), 1, repo, nil); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(m.Root, checkoutBaseDir, MirrorKey(repo))
	head := f.git(base, "rev-parse", "HEAD")
	m.BaseRemover = func(m Maker) Remover {
		return Remover{Maker: m, AuthorizeProof: func(ctx context.Context, _, _ string) error { <-ctx.Done(); return ctx.Err() }}
	}
	f.write("a", "second commit\n")
	f.git(f.clone, "commit", "-qam", "Advance start commit")
	f.git(f.clone, "push", "-q", "origin", "main")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	dst, err := m.Clone(ctx, 2, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("base proof exhausted clone deadline")
	}
	equalCheckouts(t, f, dst, f.clone)
	if got := f.git(base, "rev-parse", "HEAD"); got != head {
		t.Fatal("timed-out base proof retired the checkout")
	}
}
