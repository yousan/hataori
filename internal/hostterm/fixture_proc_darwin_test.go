package hostterm

import "golang.org/x/sys/unix"

// socketPeer returns the pid of the peer of the connected Unix socket fd:
// for a client, the process that listens.
func socketPeer(fd int) (int, error) {
	return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}

// processStart returns when process pid started, in microseconds, as the
// kernel recorded it then.
func processStart(pid int) (int64, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		return 0, false
	}
	t := k.Proc.P_starttime
	us := int64(t.Sec)*1e6 + int64(t.Usec)
	return us, us > 0
}
