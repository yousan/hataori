//go:build unix

package main

import (
	"fmt"
	"os"
	"syscall"
)

// fileID names the file fi describes by its device and inode, not a path.
func fileID(fi os.FileInfo) (string, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), true
}
