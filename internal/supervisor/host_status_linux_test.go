//go:build linux

package supervisor

import (
	"io/fs"
	"testing"

	"golang.org/x/sys/unix"
)

func TestHostStatusLinuxDiskSource(t *testing.T) {
	for _, tc := range []struct {
		fragment, block int64
		want            uint64
	}{{1024, 4096, 3072}, {0, 4096, 12288}} {
		calls := 0
		n, err := hostDiskAvailableAt("configured-root", func(root string, s *unix.Statfs_t) error {
			calls++
			if root != "configured-root" {
				t.Fatal(root)
			}
			*s = unix.Statfs_t{Bavail: 3, Bfree: 7, Frsize: tc.fragment, Bsize: tc.block}
			return nil
		})
		if err != nil || n != tc.want || calls != 1 {
			t.Fatalf("%+v: %d, %v, calls=%d", tc, n, err, calls)
		}
	}
	calls := 0
	_, err := hostDiskAvailableAt("missing-root", func(root string, s *unix.Statfs_t) error {
		calls++
		if root != "missing-root" {
			t.Fatal("fell back to another filesystem")
		}
		*s = unix.Statfs_t{Bavail: 123, Bsize: 4096}
		return fs.ErrNotExist
	})
	if err == nil || calls != 1 {
		t.Fatalf("unreadable root: %v, %d", err, calls)
	}
}
