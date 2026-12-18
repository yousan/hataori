package plugin

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// bootID is this boot's id, which the kernel makes anew at each boot.
func bootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b)), err
}

// ownProcesses lists the processes that run as this OS user.
func ownProcesses() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		st, err := os.Stat("/proc/" + e.Name())
		if err != nil {
			continue // gone
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) == os.Getuid() {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// idOf is the device and inode of the file fi describes.
func idOf(fi os.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{dev: st.Dev, ino: st.Ino}, true
}

// mountOf is id, the file at path, with the mount it is found through,
// which a descriptor's fdinfo shows in place of its device. Without one,
// before Linux 5.8, mnt stays 0 and holds looks at no descriptor.
func mountOf(path string, id fileID) (fileID, error) {
	var stx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_INO|unix.STATX_MNT_ID, &stx); err != nil {
		return fileID{}, err
	}
	if stx.Ino != id.ino || unix.Mkdev(stx.Dev_major, stx.Dev_minor) != id.dev {
		return fileID{}, fmt.Errorf("the run's mark changed while it was read")
	}
	if stx.Mask&unix.STATX_MNT_ID != 0 {
		id.mnt = stx.Mnt_id
	}
	return id, nil
}

// holds reports whether process pid has the file mark open for reading,
// which only a process that inherited it can: the mark's mode lets no
// process open it so again. One opened with O_PATH, which needs no
// permission, does not count. A descriptor's flags, inode and mount are
// read at once from its fdinfo, so they are of one open file even when
// the descriptor is closed and reused meanwhile; a kernel whose fdinfo
// shows no inode (before Linux 5.14) is not looked at. A process whose
// descriptors cannot be read is not of the run, as one whose environment
// cannot be: Linux shows both or neither, and one that shows neither, as
// a process that is not dumpable, stays so.
func holds(pid int, mark fileID) (bool, error) {
	if mark.ino == 0 || mark.mnt == 0 {
		return false, nil
	}
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return false, nil // gone, or not readable
	}
	for _, fd := range fds {
		info, err := os.ReadFile(fmt.Sprintf("/proc/%d/fdinfo/%s", pid, fd.Name()))
		if err != nil {
			continue // closed meanwhile
		}
		if d, ok := fdInfo(info); ok && d.ino == mark.ino && d.mnt == mark.mnt && d.flags&unix.O_PATH == 0 {
			return true, nil
		}
	}
	return false, nil
}

// descriptor is what /proc/<pid>/fdinfo/<fd> shows of an open file.
type descriptor struct {
	flags    int
	ino, mnt uint64
}

// fdInfo reads the flags, in octal, the inode and the mount of an fdinfo.
func fdInfo(info []byte) (descriptor, bool) {
	var d descriptor
	var seen int
	for _, l := range strings.Split(string(info), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "flags":
			f, err := strconv.ParseInt(v, 8, 64)
			if err != nil {
				return d, false
			}
			d.flags, seen = int(f), seen|1
		case "ino":
			i, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return d, false
			}
			d.ino, seen = i, seen|2
		case "mnt_id":
			m, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return d, false
			}
			d.mnt, seen = m, seen|4
		}
	}
	return d, seen == 7
}

// killIfOfRun kills process pid with SIGKILL when it is of this OS user and
// its environment holds marker, or it holds the file mark open. The
// process is held by a pidfd opened before it is checked: if pid is given
// to another process meanwhile, the check may read that one, but the
// signal goes to the process the pidfd holds, which is then gone, and
// reaches nobody.
func killIfOfRun(pid int, marker string, mark fileID) (bool, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("pidfd: %w", err) // without one, nothing is signalled
	}
	defer unix.Close(fd)
	st, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	if err != nil {
		return false, nil // gone
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != os.Getuid() {
		return false, nil
	}
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil || !hasEnv(env, marker) {
		if held, _ := holds(pid, mark); !held {
			return false, nil
		}
	}
	if err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		return false, err
	}
	// It is gone when the pidfd is readable: waited for up to a second, so
	// that the plugin does not start while it still holds files.
	unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 1000)
	return true, nil
}
