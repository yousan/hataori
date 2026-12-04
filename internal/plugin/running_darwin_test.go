package plugin

import (
	"os"

	"golang.org/x/sys/unix"
)

// running reports whether process pid runs: it exists and is no zombie.
func running(pid int) bool {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	const zombie = 5 // SZOMB
	return err == nil && len(procs) == 1 && int(procs[0].Proc.P_pid) == pid && procs[0].Proc.P_stat != zombie
}

// openNotForReading opens path with O_EVTONLY, for events only.
func openNotForReading(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
