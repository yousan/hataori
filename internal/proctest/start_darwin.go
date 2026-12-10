package proctest

import (
	"time"

	"golang.org/x/sys/unix"
)

// Start returns when process pid started, by the wall clock. It returns
// false when there is no such process or its start cannot be read.
func Start(pid int) (time.Time, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		return time.Time{}, false
	}
	return time.Unix(k.Proc.P_starttime.Unix()), true
}

// Ended reports whether process pid has ended: it is gone, or a zombie
// its parent has not reaped yet (SZOMB in <sys/proc.h>).
func Ended(pid int) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		return true
	}
	const zombie = 5
	return k.Proc.P_stat == zombie
}

// stopped reports whether process pid is stopped by a signal (SSTOP in
// <sys/proc.h>).
func stopped(pid int) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		return false
	}
	const stop = 4
	return k.Proc.P_stat == stop
}

// children returns the processes whose parent is pid.
func children(pid int) []int {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	var out []int
	for _, k := range all {
		if k.Eproc.Ppid == int32(pid) && k.Proc.P_pid > 1 {
			out = append(out, int(k.Proc.P_pid))
		}
	}
	return out
}
