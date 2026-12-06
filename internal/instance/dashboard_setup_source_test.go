package instance

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDashboardSetupSourceIsPrivateConfinedAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	path := filepath.Join(dir, ConfigFile)
	data := []byte("fixture-config-only")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadDashboardSource(root)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("private regular source not read")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDashboardSource(root); err == nil {
		t.Fatal("read public source")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDashboardSource(root); err == nil {
		t.Fatal("source escaped instance root")
	}
	unchanged, err := os.ReadFile(outside)
	if err != nil || !bytes.Equal(unchanged, data) {
		t.Fatal("reader mutated source")
	}
}
