package main

import (
	"bytes"
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// fileMounts lists the mounted filesystems (getfsstat). macOS has no bind
// mounts: each shows its filesystem from its root. A filesystem not on a
// local device (a network share, FUSE, an automounter map) can show
// another's directories, so it is not proved: its dev is "".
func fileMounts() ([]fileMount, error) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	buf := make([]unix.Statfs_t, n+8) // room for a mount made meanwhile
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	if n >= len(buf) {
		return nil, errors.New("the mounts changed while they were listed")
	}
	mounts := make([]fileMount, 0, n)
	for _, st := range buf[:n] {
		from, on := cString(st.Mntfromname[:]), cString(st.Mntonname[:])
		m := fileMount{root: "/", point: on}
		if st.Flags&unix.MNT_LOCAL != 0 && strings.HasPrefix(from, "/dev/") {
			m.dev = from
		}
		mounts = append(mounts, m)
	}
	return mounts, nil
}

func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
