package main

import (
	"bytes"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// canonicalDir returns the path of the open directory d as the kernel
// names it without firmlinks: /System/Volumes/Data/private/var, never
// /private/var, so that both spellings of a directory give one path.
func canonicalDir(d *os.File) (string, error) {
	buf := make([]byte, unix.PathMax) // the most F_GETPATH_NOFIRMLINK writes
	if _, _, errno := unix.Syscall(unix.SYS_FCNTL, d.Fd(), unix.F_GETPATH_NOFIRMLINK, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", errno
	}
	n := bytes.IndexByte(buf, 0)
	if n < 0 {
		n = len(buf)
	}
	return string(buf[:n]), nil
}
