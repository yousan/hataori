package tmux

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Older tmux compatibility tests run on Linux. Retain ownership when its
// server daemonizes, so no adopted server PID can be reused before cleanup.
func ownFixtureDaemons() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

// Read the monitor's children without starting ps (which could itself be
// reaped between a snapshot and inspection). No child waits run concurrently.
func adoptedFixtureServers() ([]*os.Process, error) {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var out []*os.Process
	for _, task := range tasks {
		b, err := os.ReadFile(filepath.Join("/proc/self/task", task.Name(), "children"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return out, err
		}
		for _, field := range strings.Fields(string(b)) {
			pid, err := strconv.Atoi(field)
			if err != nil {
				return out, err
			}
			if pid <= 1 || seen[pid] {
				continue
			}
			seen[pid] = true
			p, err := os.FindProcess(pid)
			if err != nil {
				return out, err
			}
			out = append(out, p)
		}
	}
	return out, nil
}
