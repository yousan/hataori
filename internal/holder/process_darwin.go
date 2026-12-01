package holder

import (
	"errors"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func processEnded(pid int, recorded time.Time) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}
	const zombie = 5 // SZOMB in <sys/proc.h>
	return k.Proc.P_stat == zombie || time.Unix(k.Proc.P_starttime.Unix()).After(recorded)
}
