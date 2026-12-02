//go:build linux

package adminmetrics

import (
	"golang.org/x/sys/unix"
	"io"
	"os"
)

// PlatformHost is invoked by the opt-in executable, including the isolated
// hosted-Linux acceptance process. Ordinary unit tests inject OS boundaries.
// dataDir selects a filesystem; no contents in that directory are read.
func PlatformHost(dataDir string) HostReader {
	read := func(path string) ([]byte, bool) {
		f, e := os.Open(path)
		if e != nil {
			return nil, false
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 65537))
		return b, e == nil && len(b) <= 65536
	}
	return linuxHost(dataDir, read, unix.Statfs)
}

// Inject only at the OS boundary so Linux test instances exercise the same
// source assembly and collector without accessing the execution host.
func linuxHost(dataDir string, read func(string) ([]byte, bool), statfs func(string, *unix.Statfs_t) error) HostReader {
	return func() RawHost {
		r := RawHost{}
		r.Stat, r.StatOK = read("/proc/stat")
		r.Meminfo, r.MemoryOK = read("/proc/meminfo")
		r.Loadavg, r.LoadOK = read("/proc/loadavg")
		var s unix.Statfs_t
		if statfs(dataDir, &s) == nil {
			setDisk(&r, s)
		}
		return r
	}
}

func setDisk(r *RawHost, s unix.Statfs_t) {
	size := s.Frsize
	if size == 0 {
		size = s.Bsize
	}
	if size > 0 && s.Blocks <= ^uint64(0)/uint64(size) && s.Bfree <= s.Blocks && s.Bavail <= s.Bfree {
		r.DiskTotal = s.Blocks * uint64(size)
		r.DiskFree = s.Bfree * uint64(size)
		r.DiskAvailable = s.Bavail * uint64(size)
		r.DiskOK = true
	}
}
