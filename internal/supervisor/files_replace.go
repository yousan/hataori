package supervisor

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// Retained names are deliberately outside tmpPrefix: neither ordinary cleanup
// nor restart recovery owns the displaced inode. An editor may still have it
// open for writing even after the replacement was checked. Never collect it
// automatically, including when its current bytes match a known version.
const replacedPrefix = ".files-replaced-"

const errReplacementConflict = refusal("the file changed during replacement; displaced content is retained in a .files-replaced- file beside it")

// errFileInstalled keeps post-exchange errors from erasing the notification or
// work-report association of a write that has already changed the destination.
var errFileInstalled = errors.New("the new file was installed")

func replacementName(tmp string) string {
	return replacedPrefix + strings.TrimPrefix(tmp, tmpPrefix)
}

// replace exchanges whole files without unlinking the destination. The extra
// name is kept even on an uncertain failure; cleanup owns only w.tmp.
func (s *ScopeFiles) replace(parent *os.Root, w placing, as *access) (err error) {
	parts := w.parts()
	name := parts[len(parts)-1]
	kept := replacementName(w.tmp)
	if err := parent.Link(w.tmp, kept); err != nil {
		return fault("reserving the displaced file's name", err)
	}
	d, err := parent.Open(".")
	if err != nil {
		return fault("opening the replacement directory", err)
	}
	defer d.Close()
	// Persist the recovery name before the exchange. There is no destructive
	// fallback on a filesystem that cannot exchange or sync these names.
	if err := d.Sync(); err != nil {
		return fault("syncing the recovery name", err)
	}
	if err := exchangeFiles(int(d.Fd()), kept, name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errMeanwhile
		}
		return fault("exchanging the file with its retained predecessor", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(errFileInstalled, err)
		}
	}()
	if err := d.Sync(); err != nil {
		return fault("syncing the retained file's name", err)
	}
	s.step("exchanged")
	// Reject non-regular entries and verify the opened inode before syncing:
	// os.Root can follow an internal symlink even with O_NOFOLLOW.
	before, err := parent.Lstat(kept)
	if err != nil || !before.Mode().IsRegular() {
		return errReplacementConflict
	}
	old, err := parent.OpenFile(kept, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errReplacementConflict
	}
	defer old.Close()
	st, err := old.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(before, st) {
		return errReplacementConflict
	}
	if err := old.Sync(); err != nil {
		return fault("syncing the displaced file", err)
	}
	previous, err := s.look(parent, kept, w.path)
	if err != nil || previous == nil || previous.Version != w.was || previous.access != *as {
		return errReplacementConflict
	}
	// place owns ordinary scratch cleanup. The retained predecessor is never
	// passed to it; do not add another check-then-remove boundary here.
	return nil
}
