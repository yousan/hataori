package reviewauthor

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/yousan/hataori/internal/store"
	"golang.org/x/sys/unix"
)

var ErrBusy = errors.New("another author reconciliation owns this instance; no update attempted")

// Lock serializes this command's invocations using an advisory flock on the
// existing database inode, opened read-only. SQLite's own locks are separate:
// this does not freeze sessions and never replaces source/head revalidation.
// It creates no file, writes no database bytes and starts no daemon.
func Lock(root string) (func(), error) {
	if root == "" {
		return nil, ErrSource
	}
	f, err := os.Open(filepath.Join(root, store.File))
	if err != nil {
		return nil, ErrSource
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrSource
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, ErrSource
	}
	var once sync.Once
	return func() {
		once.Do(func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); _ = f.Close() })
	}, nil
}
