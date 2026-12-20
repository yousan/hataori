//go:build !linux || android

package supervisor

import (
	"os"
	"testing"
)

func TestSnapshotStateFilesystemUnsupported(t *testing.T) {
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if model, err := snapshotStateFilesystem(f); model != 0 || err != errSnapshot {
		t.Fatalf("unsupported build accepted: model=%d err=%v", model, err)
	}
}
