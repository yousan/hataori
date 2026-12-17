package workspace

import (
	"os"
	"syscall"
)

// macOS keeps the ordinary checkout path until clonefile is supported here.
func cloneFileBlocks(dst, src *os.File) error { return syscall.ENOTSUP }
