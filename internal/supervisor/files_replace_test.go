package supervisor

import (
	"context"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFilesFinalReplacementKeepsConcurrentEdit(t *testing.T) {
	for _, op := range []string{"write", "edit"} {
		for _, how := range []string{"in-place", "new-inode"} {
			for _, step := range []string{"written", "placing"} {
				t.Run(op+"/"+how+"/"+step, func(t *testing.T) {
					f := newFilesFixture(t)
					put(t, f.dir, "plan.md", "base")
					reached := false
					f.files.Hook = func(at string) {
						if at != step {
							return
						}
						reached = true
						if how == "in-place" {
							put(t, f.dir, "plan.md", "person's only copy")
						} else {
							put(t, f.dir, "editor-save", "person's only copy")
							if err := os.Rename(filepath.Join(f.dir, "editor-save"), filepath.Join(f.dir, "plan.md")); err != nil {
								t.Fatal(err)
							}
						}
					}
					r := writeOf("plan.md", "agent replacement", versionOf("base"))
					if op == "edit" {
						r = editOf("plan.md", "base", "agent replacement")
					}
					ans, err := f.own.Files(context.Background(), r)
					if !reached {
						t.Fatal("replacement boundary was not reached")
					}
					assertFileContentRecoverable(t, f.dir, "person's only copy")
					if err == nil && ans.Refused == "" {
						t.Fatal("concurrent edit was not reported")
					}
					if err := f.files.Store.Close(); err != nil {
						t.Fatal(err)
					}
					restarted := openFilesFixture(t, f.root)
					if err := restarted.files.Sweep(context.Background()); err != nil {
						t.Fatal(err)
					}
					assertFileContentRecoverable(t, restarted.dir, "person's only copy")
					// A subsequent write must not collect a person's retained content.
					made(t, restarted.own, writeOf("unrelated.md", "next", ""))
					assertFileContentRecoverable(t, restarted.dir, "person's only copy")
				})
			}
		}
	}
}

func assertFileContentRecoverable(t *testing.T, dir, want string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) == want {
			return
		}
	}
	t.Fatalf("concurrent edit lost: no retained file contains %q", want)
}

// An editor can keep the old inode open across replacement. Removing a backup
// after a second version check would merely move the original race.
func TestFilesReplacementKeepsOpenEditor(t *testing.T) {
	for _, step := range []string{"exchanged", "after-answer"} {
		t.Run(step, func(t *testing.T) {
			f := newFilesFixture(t)
			put(t, f.dir, "plan.md", "base")
			editor, err := os.OpenFile(filepath.Join(f.dir, "plan.md"), os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer editor.Close()
			save := func() {
				if err := editor.Truncate(0); err != nil {
					t.Fatal(err)
				}
				if _, err := editor.WriteAt([]byte("late editor save"), 0); err != nil {
					t.Fatal(err)
				}
				if err := editor.Sync(); err != nil {
					t.Fatal(err)
				}
			}
			reached := false
			f.files.Hook = func(at string) {
				if at == step {
					reached = true
					save()
				}
			}
			ans, err := f.own.Files(context.Background(), writeOf("plan.md", "agent replacement", versionOf("base")))
			if step == "exchanged" {
				if !reached || err == nil && ans.Refused == "" {
					t.Fatalf("conflict not reported: %+v, %v", ans, err)
				}
			} else {
				if err != nil || ans.Refused != "" {
					t.Fatalf("replacement failed: %+v, %v", ans, err)
				}
				save()
			}
			if got := holds(t, f.dir, "plan.md"); got != "agent replacement" {
				t.Fatalf("replacement is not whole: %q", got)
			}
			assertFileContentRecoverable(t, f.dir, "late editor save")
			if err := f.files.Store.Close(); err != nil {
				t.Fatal(err)
			}
			restarted := openFilesFixture(t, f.root)
			if err := restarted.files.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
			assertFileContentRecoverable(t, restarted.dir, "late editor save")
		})
	}
}

func TestFilesReplacementCrashKeepsConflict(t *testing.T) {
	const fixtureEnv = "HATAORI_TEST_REPLACEMENT_CRASH_ROOT"
	const editorEnv = "HATAORI_TEST_REPLACEMENT_CRASH_EDITOR"
	if root := os.Getenv(fixtureEnv); root != "" {
		f := openFilesFixture(t, root)
		f.files.Hook = func(step string) {
			switch step {
			case "placing":
				if os.Getenv(editorEnv) == "new-inode" {
					put(t, f.dir, "editor-save", "person's only copy")
					if err := os.Rename(filepath.Join(f.dir, "editor-save"), filepath.Join(f.dir, "plan.md")); err != nil {
						t.Fatal(err)
					}
				} else {
					put(t, f.dir, "plan.md", "person's only copy")
				}
			case "exchanged":
				// Only this test-owned child signals itself.
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
		ans, err := f.own.Files(context.Background(), writeOf("plan.md", "agent replacement", versionOf("base")))
		t.Fatalf("child did not stop at the exchange: %+v, %v", ans, err)
	}
	for _, how := range []string{"in-place", "new-inode"} {
		t.Run(how, func(t *testing.T) {
			f := newFilesFixture(t)
			put(t, f.dir, "plan.md", "base")
			cmd := osexec.Command(os.Args[0], "-test.run=^TestFilesReplacementCrashKeepsConflict$")
			cmd.Env = append(os.Environ(), fixtureEnv+"="+f.root, editorEnv+"="+how)
			out, err := cmd.CombinedOutput()
			var exit *osexec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("child did not die at the exchange: %v, %s", err, out)
			}
			if f.recorded(t) != 1 {
				t.Fatal("write was already settled")
			}
			assertFileContentRecoverable(t, f.dir, "person's only copy")
			if err := f.files.Store.Close(); err != nil {
				t.Fatal(err)
			}
			restarted := openFilesFixture(t, f.root)
			if err := restarted.files.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
			if restarted.recorded(t) != 0 {
				t.Fatal("write was not settled after restart")
			}
			assertFileContentRecoverable(t, restarted.dir, "person's only copy")
			if got := holds(t, restarted.dir, "plan.md"); got != "agent replacement" {
				t.Fatalf("replacement is not whole: %q", got)
			}
		})
	}
}

func TestFilesReplacementRetainsNonRegularDestination(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "pipe"} {
		t.Run(kind, func(t *testing.T) {
			f := newFilesFixture(t)
			put(t, f.dir, "plan.md", "base")
			put(t, f.outside, "private.md", "outside content")
			f.files.Hook = func(step string) {
				if step != "placing" {
					return
				}
				at := filepath.Join(f.dir, "plan.md")
				if err := os.Remove(at); err != nil {
					t.Fatal(err)
				}
				var err error
				switch kind {
				case "symlink":
					err = os.Symlink(filepath.Join(f.outside, "private.md"), at)
				case "directory":
					put(t, f.dir, "plan.md/kept.md", "person's only copy")
				case "pipe":
					err = syscall.Mkfifo(at, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			ans, err := f.own.Files(context.Background(), writeOf("plan.md", "agent replacement", versionOf("base")))
			if err == nil && ans.Refused == "" {
				t.Fatal("non-regular replacement was not reported")
			}
			names, err := filepath.Glob(filepath.Join(f.dir, replacedPrefix+"*"))
			if err != nil || len(names) != 1 {
				t.Fatalf("retained names: %v, %v", names, err)
			}
			st, err := os.Lstat(names[0])
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				if st.Mode()&os.ModeSymlink == 0 {
					t.Fatal("symlink was not retained")
				}
			case "directory":
				if !st.IsDir() || holds(t, names[0], "kept.md") != "person's only copy" {
					t.Fatal("directory was not retained")
				}
			case "pipe":
				if st.Mode()&os.ModeNamedPipe == 0 {
					t.Fatal("pipe was not retained")
				}
			}
			if holds(t, f.outside, "private.md") != "outside content" {
				t.Fatal("outside content changed")
			}
			if err := f.files.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(names[0]); err != nil {
				t.Fatal("recovery removed the displaced entry:", err)
			}
		})
	}
}
