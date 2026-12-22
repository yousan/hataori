package desktopstate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRootRecognitionNeverCreatesOrInitializesUnregisteredDatabase(t *testing.T) {
	for _, partial := range []bool{false, true} {
		root := rootFixture(t)
		dir := filepath.Join(root, "state", "desktop")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "launcher.initialization"), []byte(initializationMagic), 0600); err != nil {
			t.Fatal(err)
		}
		database := filepath.Join(dir, "launcher.sqlite")
		if partial {
			if err := os.WriteFile(database, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if ok, _ := RecognizesRoot(root); ok {
			t.Fatal("unregistered root accepted")
		}
		data, err := os.ReadFile(database)
		if partial {
			if err != nil || len(data) != 0 {
				t.Fatal("partial database changed", len(data), err)
			}
		} else if !os.IsNotExist(err) {
			t.Fatal("database created during recognition", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		count := 1
		if partial {
			count++
		}
		if len(entries) != count {
			t.Fatal("recognition created recovery files", entries)
		}
	}
	// Even a complete status-created DB is not an actual app registration.
	root := rootFixture(t)
	s, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	before, err := os.ReadFile(filepath.Join(root, "state/desktop/launcher.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := RecognizesRoot(root); ok || err != nil {
		t.Fatal(ok, err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "state/desktop/launcher.sqlite"))
	if string(before) != string(after) {
		t.Fatal("unregistered database changed")
	}
}

func TestRootRecognitionReadsActualRegistrationWithoutWrites(t *testing.T) {
	ctx := context.Background()
	root := rootFixture(t)
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	selected := stagedFixture(t, s, "1.0.0")
	if err := s.Register(ctx, selected); err != nil {
		t.Fatal(err)
	}
	s.Close()
	file := filepath.Join(root, "state/desktop/launcher.sqlite")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := RecognizesRoot(root); !ok || err != nil {
		t.Fatal(ok, err)
	}
	after, err := os.ReadFile(file)
	if err != nil || string(after) != string(before) {
		t.Fatal("recognition changed established registration", err)
	}
}
