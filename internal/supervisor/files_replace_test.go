package supervisor

import (
	"context"
	"os"
	"path/filepath"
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
