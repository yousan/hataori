//go:build linux

package adminmetrics

import (
	"golang.org/x/sys/unix"
	"testing"
)

// Synthetic syscall structures only; never invoke PlatformHost/Statfs.
func TestDiskFragmentUnits(t *testing.T) {
	s := unix.Statfs_t{Blocks: 100, Bfree: 40, Bavail: 30, Bsize: 4096, Frsize: 1024}
	r := RawHost{}
	setDisk(&r, s)
	if !r.DiskOK || r.DiskTotal != 102400 || r.DiskFree != 40960 || r.DiskAvailable != 30720 {
		t.Fatalf("wrong units: %+v", r)
	}
	s.Frsize = 0
	r = RawHost{}
	setDisk(&r, s)
	if !r.DiskOK || r.DiskTotal != 409600 {
		t.Fatal("fallback")
	}
	s.Blocks = ^uint64(0)
	r = RawHost{}
	setDisk(&r, s)
	if r.DiskOK {
		t.Fatal("overflow accepted")
	}
}
