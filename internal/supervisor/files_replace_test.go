package supervisor

import (
	"context"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestFilesReplacementConflictAccountsForInstalledWrite(t *testing.T) {
	for _, path := range append(append([]string{}, UserFiles...), WorkPath) {
		t.Run(path, func(t *testing.T) {
			f := newFilesFixture(t)
			ctx := context.Background()
			put(t, f.dir, path, "base")
			f.files.Hook = func(step string) {
				if step == "placing" {
					put(t, f.dir, path, "person's edit")
				}
			}
			ans, err := f.own.Files(ctx, writeOf(path, "installed", versionOf("base")))
			if !errors.Is(err, errFileInstalled) || !strings.Contains(err.Error(), "the new file was installed") {
				t.Fatalf("installed conflict was not reported: %+v, %v", ans, err)
			}
			if got := holds(t, f.dir, path); got != "installed" {
				t.Fatalf("installed content = %q", got)
			}
			if err := f.files.Ended(ctx, "c1", filesOwn, 1); err != nil {
				t.Fatal(err)
			}
			if path == WorkPath {
				var count int
				err := f.files.Store.DB.QueryRow(`SELECT count(*) FROM supervisor_writes WHERE path = ? AND version = ? AND done = 1`, path, versionOf("installed")).Scan(&count)
				if err != nil || count != 1 {
					t.Fatalf("installed work report association = %d, %v", count, err)
				}
				w := &Waker{Core: workCore(f), Scope: "c1", Owner: "p", Log: f.files.Log}
				if got := w.workReportContext(ctx, f.dir, versionOf("installed"), completedWork()); !strings.Contains(got, "Pending work report") {
					t.Fatalf("installed work report context = %s", got)
				}
			} else {
				turns, err := f.files.Untold(ctx, "c1")
				if err != nil || len(turns) != 1 || len(turns[0].Names) != 1 || turns[0].Names[0] != path {
					t.Fatalf("installed user-file notification = %+v, %v", turns, err)
				}
			}
		})
	}
}

// Known unresolved finding 3 of PR #1497 / issue #1464: even a definite exchange failure retains a
// proposal. This characterizes the held behavior, not a successful leak fix.
// The initial no-proposal regression failed; do not add a check/unlink race to
// make it pass without an independently reviewed cleanup boundary.
func TestFilesReplacementMissingDestinationRetainsProposal(t *testing.T) {
	f := newFilesFixture(t)
	put(t, f.dir, "plan.md", "base")
	f.files.Hook = func(step string) {
		if step == "placing" {
			if err := os.Rename(filepath.Join(f.dir, "plan.md"), filepath.Join(f.dir, "saved.md")); err != nil {
				t.Fatal(err)
			}
		}
	}
	ans, err := f.own.Files(context.Background(), writeOf("plan.md", "proposal", versionOf("base")))
	if err != nil || ans.Refused == "" {
		t.Fatalf("missing destination = %+v, %v", ans, err)
	}
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	retained := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), replacedPrefix) {
			retained++
			if got := holds(t, f.dir, e.Name()); got != "proposal" {
				t.Fatalf("retained proposal = %q", got)
			}
		}
		if strings.HasPrefix(e.Name(), tmpPrefix) {
			t.Errorf("ordinary scratch was not settled: %s", e.Name())
		}
	}
	if retained != 1 {
		t.Fatalf("retained proposals = %d, want the documented unresolved one", retained)
	}
	if got := holds(t, f.dir, "saved.md"); got != "base" {
		t.Fatalf("saved destination = %q", got)
	}
}

func TestFilesReplacementQuotaExplainsRetainedContent(t *testing.T) {
	for _, work := range []bool{false, true} {
		t.Run(map[bool]string{false: "Files", true: "work_record"}[work], func(t *testing.T) {
			f := newFilesFixture(t)
			m := workMCP(f, "c1", filesOwn)
			path := "plan.md"
			if work {
				path = WorkPath
				if got, bad := writeWork(t, m, completedWork(), ""); bad {
					t.Fatal(got)
				}
			} else {
				put(t, f.dir, path, "base")
			}
			before := holds(t, f.dir, path)
			put(t, f.dir, replacedPrefix+"fixture", "base")
			sized(t, f.dir, "full", dirBytes)
			var message string
			if work {
				r := completedWork()
				r.Objective = "Changed objective"
				got, bad := writeWork(t, m, r, versionOf(before))
				if !bad {
					t.Fatal("over-quota work record was accepted")
				}
				message = got
			} else {
				_, err := f.own.Files(context.Background(), writeOf(path, "new", versionOf(before)))
				if err == nil {
					t.Fatal("over-quota write was accepted")
				}
				message = err.Error()
			}
			for _, want := range []string{"retained recovery: 1 entries, 4 bytes", ".files-replaced-* beside replaced files", "more than 20 MB"} {
				if !strings.Contains(message, want) {
					t.Errorf("quota refusal missing %q: %s", want, message)
				}
			}
			if holds(t, f.dir, path) != before || holds(t, f.dir, replacedPrefix+"fixture") != "base" {
				t.Fatal("quota refusal changed existing content")
			}
		})
	}
}

// A quota refusal in a directory with no retained predecessor names only the
// limit: it must not point at retained recovery files that are not there.
func TestFilesQuotaWithoutRetention(t *testing.T) {
	f := newFilesFixture(t)
	put(t, f.dir, "plan.md", "base")
	sized(t, f.dir, "full", dirBytes)
	_, err := f.own.Files(context.Background(), writeOf("plan.md", "new", versionOf("base")))
	if err == nil {
		t.Fatal("over-quota write was accepted")
	}
	if msg := err.Error(); !strings.Contains(msg, "more than 20 MB") || strings.Contains(msg, "retained recovery") || strings.Contains(msg, replacedPrefix) {
		t.Errorf("quota refusal without retained entries: %s", msg)
	}
	if holds(t, f.dir, "plan.md") != "base" {
		t.Fatal("quota refusal changed existing content")
	}
}

func TestFilesReplacementCrashAccountsForInstalledWrite(t *testing.T) {
	const rootEnv = "HATAORI_TEST_INSTALLED_CRASH_ROOT"
	const pathEnv = "HATAORI_TEST_INSTALLED_CRASH_PATH"
	if root := os.Getenv(rootEnv); root != "" {
		f := openFilesFixture(t, root)
		path := os.Getenv(pathEnv)
		f.files.Hook = func(step string) {
			if step != "exchanged" {
				return
			}
			// An editor saves the installed text into a different inode. The
			// proposal scratch is no longer a hard link to the destination.
			put(t, f.dir, "editor-save", "installed")
			if err := os.Rename(filepath.Join(f.dir, "editor-save"), filepath.Join(f.dir, path)); err != nil {
				t.Fatal(err)
			}
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		ans, err := f.own.Files(context.Background(), writeOf(path, "installed", versionOf("base")))
		t.Fatalf("child did not stop after the editor save: %+v, %v", ans, err)
	}
	for _, path := range []string{"AGENTS.md", WorkPath} {
		t.Run(path, func(t *testing.T) {
			f := newFilesFixture(t)
			put(t, f.dir, path, "base")
			cmd := osexec.Command(os.Args[0], "-test.run=^TestFilesReplacementCrashAccountsForInstalledWrite$")
			cmd.Env = append(os.Environ(), rootEnv+"="+f.root, pathEnv+"="+path)
			out, err := cmd.CombinedOutput()
			var died *osexec.ExitError
			if !errors.As(err, &died) || died.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("child did not die at the requested boundary: %v, %s", err, out)
			}
			ctx := context.Background()
			if err := f.files.Sweep(ctx); err != nil {
				t.Fatal(err)
			}
			if holds(t, f.dir, path) != "installed" {
				t.Fatal("recovery changed the installed content")
			}
			if err := f.files.Ended(ctx, "c1", filesOwn, 1); err != nil {
				t.Fatal(err)
			}
			if path == WorkPath {
				w := &Waker{Core: workCore(f), Scope: "c1", Owner: "p", Log: f.files.Log}
				if got := w.workReportContext(ctx, f.dir, versionOf("installed"), completedWork()); !strings.Contains(got, "Pending work report") {
					t.Fatalf("recovered work report context = %s", got)
				}
			} else {
				turns, err := f.files.Untold(ctx, "c1")
				if err != nil || len(turns) != 1 || len(turns[0].Names) != 1 || turns[0].Names[0] != path {
					t.Fatalf("recovered notification = %+v, %v", turns, err)
				}
			}
		})
	}
}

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
