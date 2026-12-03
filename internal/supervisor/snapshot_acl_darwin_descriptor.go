//go:build darwin

package supervisor

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// snapshotDarwinFile carries data-fork provenance. Darwin's descriptor stat
// omits ACLs on resource forks, whose authority belongs to their data fork.
// An arbitrary *os.File is therefore insufficient input to the ACL checker.
type snapshotDarwinFile struct {
	file     *os.File
	dataFork bool
}

// snapshotDarwinOpen opens an existing single data-fork name under a pinned
// directory, without following symlinks or creating/truncating any object.
// The returned descriptor is checked later, without resolving its path again.
func snapshotDarwinOpen(parent *os.File, name string) (*snapshotDarwinFile, error) {
	if parent == nil || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return nil, errSnapshot
	}
	conn, err := parent.SyscallConn()
	if err != nil {
		return nil, errSnapshot
	}
	var opened *os.File
	err = conn.Control(func(fd uintptr) {
		var st unix.Stat_t
		if unix.Fstat(int(fd), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return
		}
		next, err := unix.Openat(int(fd), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
		if err == nil {
			// Name is diagnostic only; no later check resolves it.
			opened = os.NewFile(uintptr(next), filepath.Join(parent.Name(), name))
		}
	})
	if err != nil || opened == nil {
		if opened != nil {
			opened.Close()
		}
		return nil, errSnapshot
	}
	return &snapshotDarwinFile{file: opened, dataFork: true}, nil
}
