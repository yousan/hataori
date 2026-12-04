package plugin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// bootID is when this boot began (kern.boottime).
func bootID() (string, error) {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%06d", tv.Sec, tv.Usec), nil
}

// ownProcesses lists the processes that run as this OS user.
func ownProcesses() ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, p := range procs {
		pids = append(pids, int(p.Proc.P_pid))
	}
	return pids, nil
}

// environ returns the environment in kern.procargs2's layout: argc, a
// 32-bit integer in the host's order; the executable's path and NULs up to
// the arguments; argc arguments, each ending with a NUL; then the
// environment, each entry ending with a NUL, up to an empty string. Only
// the environment is returned, so that an argument is never taken for an
// entry of it.
func environ(args []byte) ([]byte, bool) {
	if len(args) < 4 {
		return nil, false
	}
	argc := int(int32(binary.NativeEndian.Uint32(args)))
	b := args[4:]
	i := bytes.IndexByte(b, 0) // the executable's path
	if i < 0 || argc < 0 {
		return nil, false
	}
	b = b[i:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	for range argc {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			return nil, false
		}
		b = b[i+1:]
	}
	if end := bytes.Index(b, []byte{0, 0}); end >= 0 {
		b = b[:end+1]
	}
	return b, true
}

// procOf returns process pid's start time and real user, or ok false when
// there is no such process.
func procOf(pid int) (start unix.Timeval, uid uint32, ok bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil || len(procs) != 1 || int(procs[0].Proc.P_pid) != pid {
		return start, 0, false
	}
	return procs[0].Proc.P_starttime, procs[0].Eproc.Pcred.P_ruid, true
}

// idOf is the device and inode of the file fi describes.
func idOf(fi os.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{dev: uint64(uint32(st.Dev)), ino: st.Ino}, true
}

// mountOf is id: macOS shows a descriptor's device itself.
func mountOf(_ string, id fileID) (fileID, error) {
	return id, nil
}

// What proc_info(2), behind libproc's proc_pidinfo and proc_pidfdinfo,
// takes and gives (sys/proc_info.h).
const (
	procInfoCallPidinfo   = 2 // PROC_INFO_CALL_PIDINFO
	procInfoCallPidfdinfo = 3 // PROC_INFO_CALL_PIDFDINFO
	procPidListFDs        = 1 // PROC_PIDLISTFDS: struct proc_fdinfo each
	procPidFDVnodeInfo    = 1 // PROC_PIDFDVNODEINFO: struct vnode_fdinfo
	proxFDTypeVnode       = 1 // PROX_FDTYPE_VNODE
	sizeofProcFDInfo      = 8 // int32 proc_fd, uint32 proc_fdtype
	// struct vnode_fdinfo: struct proc_fileinfo (24 bytes), which begins
	// with uint32 fi_openflags, then struct vnode_info, which begins with
	// struct vinfo_stat: uint32 vst_dev, uint16 vst_mode, uint16
	// vst_nlink, uint64 vst_ino.
	sizeofVnodeFDInfo = 176
	offsetOpenFlags   = 0
	offsetVstDev      = 24
	offsetVstIno      = 32
	fRead             = 0x1 // FREAD, in fi_openflags
)

func procInfo(call, pid, flavor int, arg uint64, buf []byte) (int, error) {
	var p unsafe.Pointer
	if len(buf) > 0 {
		p = unsafe.Pointer(&buf[0])
	}
	n, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, uintptr(call), uintptr(pid), uintptr(flavor), uintptr(arg), uintptr(p), uintptr(len(buf)))
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}

// holds reports whether process pid has the file mark open for reading,
// which only a process that inherited it can: the mark's mode lets no
// process open it so again. One opened with O_EVTONLY, for events only,
// does not count. It is false when the process is gone. A process whose descriptors cannot be read is an
// error: where its environment is not shown either, nothing else tells
// whether it is of the run, so its run's record is kept.
func holds(pid int, mark fileID) (bool, error) {
	return holdsWithProcInfo(pid, mark, procInfo)
}

// holdsWithProcInfo permits deterministic descriptor-table churn tests
// without replacing the process-wide syscall dependency.
func holdsWithProcInfo(pid int, mark fileID, procInfo func(int, int, int, uint64, []byte) (int, error)) (bool, error) {
	if mark == (fileID{}) {
		return false, nil
	}
	size, err := procInfo(procInfoCallPidinfo, pid, procPidListFDs, 0, nil) // the room the list needs
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("descriptors: %w", err)
	}
	if size < 0 {
		return false, fmt.Errorf("descriptors: invalid size %d", size)
	}
	list := make([]byte, max(size, sizeofProcFDInfo))
	info := make([]byte, sizeofVnodeFDInfo)
	// A full buffer may omit the mark; EBADF may mean it moved to an
	// unlisted slot. Neither is a complete negative ownership check.
	for range 4 {
		n, err := procInfo(procInfoCallPidinfo, pid, procPidListFDs, 0, list)
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("descriptors: %w", err)
		}
		if n < 0 || n > len(list) || n%sizeofProcFDInfo != 0 {
			return false, fmt.Errorf("descriptors: invalid list size %d", n)
		}
		full := n > len(list)-sizeofProcFDInfo
		changed := false
		for b := list[:n]; len(b) > 0; b = b[sizeofProcFDInfo:] {
			if binary.NativeEndian.Uint32(b[4:]) != proxFDTypeVnode {
				continue
			}
			fd := int32(binary.NativeEndian.Uint32(b))
			got, err := procInfo(procInfoCallPidfdinfo, pid, procPidFDVnodeInfo, uint64(fd), info)
			switch {
			case errors.Is(err, syscall.ESRCH):
				return false, nil
			case errors.Is(err, syscall.EBADF):
				changed = true
				continue // closed meanwhile; re-list if no match is found
			case err != nil:
				return false, fmt.Errorf("descriptor %d: %w", fd, err)
			case got != sizeofVnodeFDInfo:
				return false, fmt.Errorf("descriptor %d: %d bytes of vnode_fdinfo", fd, got)
			}
			flags := binary.NativeEndian.Uint32(info[offsetOpenFlags:])
			if uint64(binary.NativeEndian.Uint32(info[offsetVstDev:])) == mark.dev && binary.NativeEndian.Uint64(info[offsetVstIno:]) == mark.ino &&
				flags&fRead != 0 && flags&unix.O_EVTONLY == 0 {
				return true, nil
			}
		}
		if !full && !changed {
			return false, nil
		}
		if full {
			list = make([]byte, 2*len(list))
		}
	}
	return false, fmt.Errorf("descriptors: the list kept changing")
}

// killIfOfRun kills process pid with SIGKILL when it is of this OS user and
// its environment (kern.procargs2) holds marker, or it holds the file mark
// open. macOS 26 shows no environment of a process that runs a system
// executable, as /bin/sh, so such a process is told by mark only. macOS
// has no pidfd: the process's start time is read before it is checked and
// again just before the signal, and a pid given to another process between
// the two reads changes it, so that process is not signalled. Only the
// moment between the second read and the signal is left.
func killIfOfRun(pid int, marker string, mark fileID) (bool, error) {
	start, uid, ok := procOf(pid)
	if !ok || uid != uint32(os.Getuid()) {
		return false, nil
	}
	of := false
	if args, err := unix.SysctlRaw("kern.procargs2", pid); err == nil { // else gone, or not readable
		env, ok := environ(args)
		of = ok && hasEnv(env, marker)
	}
	if !of {
		held, err := holds(pid, mark)
		if err != nil || !held {
			return false, err
		}
	}
	if again, _, ok := procOf(pid); !ok || again != start {
		return false, nil
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		return false, err
	}
	// Waited for up to a second, so that the plugin does not start while it
	// still holds files.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if again, _, ok := procOf(pid); !ok || again != start {
			break
		}
	}
	return true, nil
}
