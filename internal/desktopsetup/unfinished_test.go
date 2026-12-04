package desktopsetup

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// unfinishedFixture writes exactly the files an earlier desktop build left when
// its setup form was closed without finishing (see issue #1193). It returns the
// instances directory and the default root inside it.
func unfinishedFixture(t *testing.T) (instances, root string) {
	t.Helper()
	// macOS reports /tmp as /private/tmp; compare against the resolved path.
	base, err := filepath.EvalSymlinks(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	instances = filepath.Join(base, "instances")
	root = filepath.Join(instances, "default")
	for _, dir := range []string{instances, root, filepath.Join(root, "config"), filepath.Join(root, "state")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{
		"state/desktop.setup-database":          []byte("hataori desktop setup database v1\n"),
		"state/desktop.setup-database-complete": []byte("hataori desktop setup database v1\n"),
		"state/hataori.db":                      make([]byte, 544768),
		"state/lock":                            nil,
		"state/native-http.lock":                nil,
		"state/native-http.json":                []byte(`{"version":"hataori 0.0.0-dev.fcfd034b","format":1}`),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return instances, root
}

var unfinishedNow = time.Date(2026, 12, 1, 9, 30, 15, 0, time.UTC)

func TestSetAsideUnfinishedMovesEarlierBuildsSetupUnderDatedNameAndDeletesNothing(t *testing.T) {
	instances, root := unfinishedFixture(t)
	moved, err := SetAsideUnfinished(root, unfinishedNow)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(instances, "default.unfinished-20261201-093015")
	if moved != want {
		t.Fatalf("moved to %q, want %q", moved, want)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("default still in place", err)
	}
	if info, err := os.Stat(filepath.Join(moved, "state", "hataori.db")); err != nil || info.Size() != 544768 {
		t.Fatal("database was not kept intact", err)
	}
	if data, err := os.ReadFile(filepath.Join(moved, "state", "native-http.json")); err != nil || !strings.Contains(string(data), "fcfd034b") {
		t.Fatal("discovery file was not kept", err)
	}
	if info, err := os.Stat(filepath.Join(moved, "config")); err != nil || !info.IsDir() {
		t.Fatal("config directory was not kept", err)
	}
	// A second leftover on the same second never replaces the first.
	root2 := filepath.Join(instances, "default")
	if err := os.Rename(moved, filepath.Join(instances, "keep")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(instances, "keep"), root2); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(want, 0o700); err != nil {
		t.Fatal(err)
	}
	again, err := SetAsideUnfinished(root2, unfinishedNow)
	if err != nil || again != want+"-2" {
		t.Fatalf("second move %q: %v", again, err)
	}
	if entries, err := os.ReadDir(want); err != nil || len(entries) != 0 {
		t.Fatal("an existing directory was replaced", err)
	}
}

func TestSetAsideUnfinishedLeavesEverythingElseUntouched(t *testing.T) {
	cases := map[string]func(t *testing.T, root string){
		"configuration exists": func(t *testing.T, root string) {
			write(t, filepath.Join(root, "config", "hataori.json"), "{}")
		},
		"registered selection state": func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "state", "desktop"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"app default marker": func(t *testing.T, root string) {
			write(t, filepath.Join(root, "desktop.local"), localMagic)
		},
		"unknown file in root": func(t *testing.T, root string) {
			write(t, filepath.Join(root, "notes.txt"), "mine")
		},
		"unknown file in state": func(t *testing.T, root string) {
			write(t, filepath.Join(root, "state", "hataori.db-wal"), "work")
		},
		"unknown file in config": func(t *testing.T, root string) {
			write(t, filepath.Join(root, "config", "desktop-token-x"), "secret")
		},
		"setup marker missing": func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, "state", "desktop.setup-database")); err != nil {
				t.Fatal(err)
			}
		},
		"setup marker not ours": func(t *testing.T, root string) {
			write(t, filepath.Join(root, "state", "desktop.setup-database"), "something else\n")
		},
		"database is a link": func(t *testing.T, root string) {
			db := filepath.Join(root, "state", "hataori.db")
			if err := os.Remove(db); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(root, "..", "elsewhere"), db); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			instances, root := unfinishedFixture(t)
			change(t, root)
			before := tree(t, instances)
			moved, err := SetAsideUnfinished(root, unfinishedNow)
			if err != nil || moved != "" {
				t.Fatalf("moved=%q err=%v", moved, err)
			}
			if after := tree(t, instances); after != before {
				t.Fatalf("root changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

func TestSetAsideUnfinishedLeavesAMissingOrBusyDefault(t *testing.T) {
	instances, root := unfinishedFixture(t)
	if moved, err := SetAsideUnfinished(filepath.Join(instances, "absent"), unfinishedNow); err != nil || moved != "" {
		t.Fatal("missing default", moved, err)
	}
	lock, err := os.OpenFile(filepath.Join(root, "state", "lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if moved, err := SetAsideUnfinished(root, unfinishedNow); err != nil || moved != "" {
		t.Fatal("a root held by a running process was moved", moved, err)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "hataori.db")); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out.WriteString(rel + ":" + info.Mode().String() + ":" + time.Duration(info.Size()).String() + ";")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}
