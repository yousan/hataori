package supervisor

import (
	"runtime"
	"testing"
)

func TestPutBackRestoreUnsupportedPlatform(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Linux behavior has disposable filesystem tests")
	}
	f := newSnapshotRoots(t)
	r := &putBackRestore{preparations: &putBackPreparations{snapshots: f.snapshots}, serialize: func(run func() error) error { return run() }}
	result, err := r.restore(f.source, putBackRef{}, snapshotRef{}, "scope", placing{path: "notes/held"}, "")
	if err == nil || result.Status != putBackRestoreRefused || result.Mutated || result.Attempt != "" {
		t.Fatal("unsupported platform attempted restoration")
	}
}
