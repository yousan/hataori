package desktopsetup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/desktopstate"
)

func TestLocalConfigReopenDoesNotAcquireRunningDaemonLease(t *testing.T) {
	root := filepath.Join(fixture(t), "default")
	r, err := LocalRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	validate := func(data []byte) error {
		if string(data) != "local fixture" {
			return errors.New("invalid")
		}
		return nil
	}
	held, err := Open(root, nil, nil, validate)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := held.CommitLocal([]byte("local fixture")); err != nil {
		t.Fatal(err)
	}
	if second, err := Open(root, nil, nil, validate); err == nil {
		second.Close()
		t.Fatal("fixture did not hold daemon lock")
	}
	exists, err := HasConfig(root, validate)
	if err != nil || !exists {
		t.Fatal("running configuration not readable", err)
	}
	if _, err := os.Stat(filepath.Join(root, "config", "desktop-token")); !os.IsNotExist(err) {
		t.Fatal("local defaults created service credentials")
	}
}

func TestLocalRootRefusesStatusOnlyOrUnrelatedExistingRoot(t *testing.T) {
	for _, statusOnly := range []bool{false, true} {
		root := fixture(t)
		if statusOnly {
			s, err := desktopstate.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			s.Close()
		}
		note := filepath.Join(root, "untracked-note")
		if err := os.WriteFile(note, []byte("retain"), 0600); err != nil {
			t.Fatal(err)
		}
		if r, err := LocalRoot(root); err == nil {
			r.Close()
			t.Fatal("unregistered root automatically adopted")
		}
		if data, err := os.ReadFile(note); err != nil || string(data) != "retain" {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, "desktop.local")); !os.IsNotExist(err) {
			t.Fatal("unrelated root marked as app-owned")
		}
	}
}
