//go:build darwin && !cgo

package supervisor

import (
	"os"
	"testing"
)

func TestSnapshotDarwinPrivateNoCGO(t *testing.T) {
	parent, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	// Use an otherwise valid data-fork descriptor, not a zero-provenance value.
	if err := os.WriteFile(parent.Name()+"/private", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	opened, err := snapshotDarwinOpen(parent, "private")
	if err != nil {
		t.Fatal(err)
	}
	defer opened.file.Close()
	if snapshotDarwinPrivate(opened, false) != errSnapshot {
		t.Fatal("unverifiable ACL accepted")
	}
}
