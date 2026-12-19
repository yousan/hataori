package supervisor

import "golang.org/x/sys/unix"

func exchangeFiles(dir int, from, to string) error {
	return unix.Renameat2(dir, from, dir, to, unix.RENAME_EXCHANGE)
}
