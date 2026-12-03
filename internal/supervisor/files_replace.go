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

// replace exchanges whole files without unlinking the destination. The extra
// name is kept even on an uncertain failure; cleanup owns only w.tmp.
func (s *ScopeFiles) replace(parent *os.Root, w placing, own *os.File, as *access) error {
	parts := w.parts()
	name := parts[len(parts)-1]
	kept := replacedPrefix + strings.TrimPrefix(w.tmp, tmpPrefix)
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
	// Match the ordinary rename's temporary-name lifecycle. drop still checks
	// identity and closes own; it cannot remove the retained predecessor.
	if ours, err := isAt(own, parent, w.tmp); err == nil && ours {
		if err := parent.Remove(w.tmp); err != nil {
			return fault("removing the daemon's own file", err)
		}
	}
	return nil
}
