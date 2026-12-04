package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	return fileID{st.Dev, st.Ino}, true
}

// holds reports whether process pid has the file mark open for reading,
// which only a process that inherited it can: the mark's mode lets no
// process open it so again. One opened with O_PATH, which needs no
// permission, does not count. A process whose descriptors cannot be read
// is not of the run, as one whose environment cannot be: Linux shows both
// or neither, and one that shows neither, as a process that is not
// dumpable, stays so.
func holds(pid int, mark fileID) (bool, error) {
	if mark == (fileID{}) {
		return false, nil
	}
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	fds, err := os.ReadDir(dir)
	if err != nil {
		return false, nil // gone, or not readable
	}
	for _, fd := range fds {
		fi, err := os.Stat(filepath.Join(dir, fd.Name())) // the file it has open
		if err != nil {
			continue // closed meanwhile
		}
		if id, ok := idOf(fi); !ok || id != mark {
			continue
		}
		info, err := os.ReadFile(fmt.Sprintf("/proc/%d/fdinfo/%s", pid, fd.Name()))
		if err != nil {
			continue // closed meanwhile
		}
		if flags, ok := fdFlags(info); ok && flags&unix.O_PATH == 0 {
			return true, nil
		}
	}
	return false, nil
}

// fdFlags reads the flags line of /proc/<pid>/fdinfo/<fd>, in octal.
func fdFlags(info []byte) (int, bool) {
	for _, l := range strings.Split(string(info), "\n") {
		if v, ok := strings.CutPrefix(l, "flags:"); ok {
			flags, err := strconv.ParseInt(strings.TrimSpace(v), 8, 64)
			return int(flags), err == nil
		}
	}
	return 0, false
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
