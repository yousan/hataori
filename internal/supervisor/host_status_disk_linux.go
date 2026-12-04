//go:build linux

package supervisor

import "golang.org/x/sys/unix"

func hostDiskAvailable(root string) (uint64, error) {
	return hostDiskAvailableAt(root, unix.Statfs)
}

func hostDiskAvailableAt(root string, statfs func(string, *unix.Statfs_t) error) (uint64, error) {
	var s unix.Statfs_t
	if err := statfs(root, &s); err != nil {
		return 0, err
	}
	size := s.Frsize
	if size == 0 {
		size = s.Bsize
	}
	return hostDiskBytes(s.Bavail, int64(size))
}
