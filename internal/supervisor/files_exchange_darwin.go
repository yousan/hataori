package supervisor

import "golang.org/x/sys/unix"

func exchangeFiles(dir int, from, to string) error {
	return unix.RenameatxNp(dir, from, dir, to, unix.RENAME_SWAP)
}
