package proctest

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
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

// parent returns the parent of process pid.
func parent(pid int) (int, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		return 0, false
	}
	return int(k.Eproc.Ppid), true
}

// executable returns the file that process pid runs: the path it was
// started with, which fails to name it when relative.
func executable(pid int) (os.FileInfo, error) {
	path, _, err := procArgs(pid)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) {
		return nil, errProcArgs
	}
	return os.Stat(path)
}

// arguments returns the command line of process pid.
func arguments(pid int) ([]string, bool) {
	_, args, err := procArgs(pid)
	return args, err == nil
}

// errProcArgs is procArgs's error for what it cannot parse.
var errProcArgs = errors.New("proctest: unexpected kern.procargs2")

// procArgs returns the path process pid was started with and its
// arguments, from kern.procargs2: the argument count, the path, NUL bytes
// up to an aligned offset, then the arguments, each ended by a NUL, and
// the environment.
func procArgs(pid int) (string, []string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", nil, err
	}
	if len(b) < 4 {
		return "", nil, errProcArgs
	}
	argc := int(binary.NativeEndian.Uint32(b))
	b = b[4:]
	end := bytes.IndexByte(b, 0)
	if end < 0 {
		return "", nil, errProcArgs
	}
	path := string(b[:end])
	b = bytes.TrimLeft(b[end:], "\x00")
	args := make([]string, 0, argc)
	for len(args) < argc {
		end := bytes.IndexByte(b, 0)
		if end < 0 {
			return "", nil, errProcArgs
		}
		args = append(args, string(b[:end]))
		b = b[end+1:]
	}
	return path, args, nil
}
