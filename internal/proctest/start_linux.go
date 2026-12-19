package proctest

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Start returns when process pid started, by the wall clock, to within a
// clock tick. It returns false when there is no such process or its start
// cannot be read.
func Start(pid int) (time.Time, bool) {
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return time.Time{}, false
	}
	// The command name, in parentheses, may hold spaces: the fields after
	// it start with the third, the state; the start is the 22nd.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return time.Time{}, false
	}
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	// Ticks since boot, at USER_HZ, which is 100 for /proc.
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return time.Time{}, false
	}
	now := time.Now()
	since := time.Duration(ts.Nano()) - time.Duration(ticks)*(time.Second/100)
	return now.Add(-since), true
}

// Ended reports whether process pid has ended: it is gone, or a zombie
// its parent has not reaped yet.
func Ended(pid int) bool {
	state, _, err := stat(pid)
	if err != nil {
		return !errors.Is(err, errStat) // gone, unless it could not be told
	}
	return state == 'Z' || state == 'X'
}

// stopped reports whether process pid is stopped by a signal.
func stopped(pid int) bool {
	state, _, err := stat(pid)
	return err == nil && state == 'T'
}

// children returns the processes whose parent is pid.
func children(pid int) []int {
	entries, _ := os.ReadDir("/proc")
	var out []int
	for _, e := range entries {
		c, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if _, ppid, err := stat(c); err == nil && ppid == pid {
			out = append(out, c)
		}
	}
	return out
}

// errStat is stat's error for a stat file it cannot parse.
var errStat = errors.New("proctest: unexpected /proc stat")

// stat returns the state and the parent of process pid, from
// /proc/<pid>/stat: R, S, D, T, Z, X and so on.
func stat(pid int) (byte, int, error) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, 0, err
	}
	// The command name, in parentheses, may hold spaces: the state and the
	// parent are the two fields after it.
	end := bytes.LastIndexByte(b, ')')
	if end < 0 {
		return 0, 0, errStat
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 2 || len(fields[0]) != 1 {
		return 0, 0, errStat
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, errStat
	}
	return fields[0][0], ppid, nil
}

// parent returns the parent of process pid.
func parent(pid int) (int, bool) {
	_, ppid, err := stat(pid)
	return ppid, err == nil
}

// executable returns the file that process pid runs.
func executable(pid int) (os.FileInfo, error) {
	return os.Stat(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
}

// arguments returns the command line of process pid.
func arguments(pid int) ([]string, bool) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil || len(b) == 0 {
		return nil, false
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00"), true
}
