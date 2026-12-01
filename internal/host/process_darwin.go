package host

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

func processInfo(pid int) (identity string, ended bool, err error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k.Proc.P_pid != int32(pid) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return "", true, nil
		}
		return "", false, errors.New("host: process identity unavailable")
	}
	const zombie = 5 // SZOMB in <sys/proc.h>
	if k.Proc.P_stat == zombie {
		return "", true, nil
	}
	boot, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil || boot == "" {
		return "", false, errors.New("host: boot identity unavailable")
	}
	return fmt.Sprintf("%s:%d:%d:%d", boot, pid, k.Proc.P_starttime.Sec, k.Proc.P_starttime.Usec), false, nil
}

func processArgs(pid int) ([]string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 || len(b) >= processArgsLimit {
		return nil, errors.New("host: process arguments unavailable or too large")
	}
	argc := int(int32(binary.NativeEndian.Uint32(b)))
	b = b[4:]
	i := bytes.IndexByte(b, 0) // executable path, then NUL padding before argv
	if i < 0 || argc < 1 {
		return nil, errors.New("host: malformed process arguments")
	}
	b = bytes.TrimLeft(b[i:], "\x00")
	return splitArgs(b, argc)
}
