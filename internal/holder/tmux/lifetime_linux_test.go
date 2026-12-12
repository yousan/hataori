package tmux

import "golang.org/x/sys/unix"

// Older tmux compatibility tests run on Linux. Retain ownership when its
// server daemonizes, so no adopted server PID can be reused before cleanup.
func ownFixtureDaemons() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}
