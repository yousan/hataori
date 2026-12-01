package holder

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// processEnded checks the kernel's process state and start time, without
// taking the host's lock. recorded is when the host wrote its own PID.
func processEnded(pid int, recorded time.Time) bool {
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	// comm may contain spaces and parentheses. Fields after its final ')'
	// start with state (3); starttime is field 22, in USER_HZ (100) ticks.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return false
	}
	f := strings.Fields(string(stat[end+1:]))
	if len(f) < 20 {
		return false
	}
	if f[0] == "Z" || f[0] == "X" {
		return true
	}
	ticks, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return false
	}
	// Read wall time first so scheduling between these reads only makes
	// the estimated start earlier. Together with tick truncation, that
	// keeps a host from appearing to start after its own PID file.
	now := time.Now()
	var boot unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot); err != nil {
		return false
	}
	started := now.Add(time.Duration(ticks)*(time.Second/100) - time.Duration(boot.Nano()))
	return started.After(recorded)
}
