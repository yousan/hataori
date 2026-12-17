package workspace

import (
	"os"

	"golang.org/x/sys/unix"
)

// clonefile creates the destination exclusively and shares blocks on supported
// filesystems. Unsupported volumes fail the probe and keep ordinary cloning.
func copyReflinkFile(dst, src string, mode os.FileMode) error {
	if err := unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW); err != nil {
		return err
	}
	return os.Chmod(dst, mode.Perm())
}
