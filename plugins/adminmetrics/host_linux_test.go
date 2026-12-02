//go:build linux

package adminmetrics

import (
	"context"
	"encoding/json"
	"golang.org/x/sys/unix"
	"testing"
	"time"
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

func TestLinuxSyntheticInstanceThirtyMinutes(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1800000000, 0), limit: 31}
	calls := map[string]int{}
	read := func(path string) ([]byte, bool) {
		calls[path]++
		switch path {
		case "/proc/stat":
			return []byte(fmtCPU(clock.waits)), true
		case "/proc/meminfo":
			return fixture(t, "proc-meminfo.txt"), true
		case "/proc/loadavg":
			return fixture(t, "proc-loadavg.txt"), true
		default:
			t.Fatalf("unexpected probe %q", path)
			return nil, false
		}
	}
	diskCalls := 0
	statfs := func(path string, s *unix.Statfs_t) error {
		if path != "synthetic-data" {
			t.Fatal("wrong filesystem selection")
		}
		diskCalls++
		*s = unix.Statfs_t{Blocks: 1000000, Bfree: 400000, Bavail: 300000, Frsize: 1, Bsize: 4096}
		return nil
	}
	b := Builtin{History: history(t, MaxRange), Clock: clock, Collector: &Collector{ReadHost: linuxHost("synthetic-data", read, statfs), Threads: grantedThreads(), Interval: time.Minute}}
	if e := b.Run(context.Background()); e != context.Canceled {
		t.Fatal(e)
	}
	if diskCalls != 31 {
		t.Fatal("missing filesystem observations")
	}
	for _, path := range []string{"/proc/stat", "/proc/meminfo", "/proc/loadavg"} {
		if calls[path] != 31 {
			t.Fatal("missing resource observations")
		}
	}
	var dump []Response
	for _, m := range Metrics {
		r, e := b.Query(context.Background(), Request{Metric: m, From: 1800000060, To: 1800001860, Step: 60})
		if e != nil {
			t.Fatal(e)
		}
		if len(r.Series) != 1 || len(r.Series[0].Points) != 31 {
			t.Fatal("missing minute boundaries")
		}
		dump = append(dump, r)
	}
	data, e := json.MarshalIndent(dump, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if string(append(data, '\n')) != string(fixture(t, "synthetic-30m.json")) {
		t.Fatal("Linux fixture instance differs from sample dump")
	}
}
