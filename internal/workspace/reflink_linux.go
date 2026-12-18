package workspace

import (
	"os"

	"golang.org/x/sys/unix"
)

// copyReflinkFile never falls back to a byte copy: unsupported filesystems
// must use the original git clone, and a partial copy must not be published.
func copyReflinkFile(dst, src string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if err = unix.IoctlFileClone(int(out.Fd()), int(in.Fd())); err == nil {
		err = out.Chmod(mode.Perm())
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
