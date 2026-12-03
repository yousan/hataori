//go:build darwin && !cgo

package supervisor

import (
	"os"
	"testing"
)

func TestSnapshotDarwinPrivateNoCGO(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "private")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if snapshotDarwinPrivate(f, false) != errSnapshot {
		t.Fatal("unverifiable ACL accepted")
	}
}
