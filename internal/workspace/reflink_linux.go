package workspace

import (
	"os"

	"golang.org/x/sys/unix"
)

func cloneFileBlocks(dst, src *os.File) error {
	return unix.IoctlFileClone(int(dst.Fd()), int(src.Fd()))
}
