package supervisor

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"syscall"

	"golang.org/x/sys/unix"
)

type putBackRestoreParent struct {
	file   *os.File
	info   os.FileInfo
	access access
	names  []string
}

type putBackRestoreManifest struct {
	Binding           putBackBinding
	PreparationDigest string
}

func (r *putBackRestore) restoreLocked(source *os.Root, ref putBackRef, original snapshotRef, scope string, w placing, current string) (result putBackRestoreResult, failure error) {
	result.Status = putBackRestoreRefused
	failure = errPutBackRestore
	retained, err := r.preparations.read(ref, original, scope, w, current)
	if err != nil {
		return
	}
	parts, err := filePath(w.path)
	if err != nil {
		return
	}
	parents, err := r.pinParents(source, parts)
	if err != nil {
		return
	}
	defer func() {
		for _, parent := range parents {
			parent.file.Close()
		}
	}()
	parent, leaf := parents[len(parents)-1].file, parts[len(parts)-1]
	live, err := snapshotOpenAt(parent, leaf, unix.O_RDONLY, 0)
	if live != nil {
		defer live.Close()
	}
	if retained.DisplacedAbsent {
		if !errors.Is(err, os.ErrNotExist) {
			return
		}
	} else {
		if err != nil {
			return
		}
		st, statErr := live.Stat()
		if statErr == nil && r.preparations.owned(live, false) {
			if sys, ok := st.Sys().(*syscall.Stat_t); ok && sys.Nlink > 1 {
				// Never adopt unknown aliases or hide a preceding retained-link
				// refusal behind a fresh preparation and a generic refusal.
				result.Status = putBackRestoreRecoveryRequired
				return
			}
		}
		if !r.currentLive(parent, leaf, live, current, 1) {
			return
		}
	}
	var liveAccess access
	if live != nil {
		liveAccess, err = accessOf(live)
		if err != nil {
			return
		}
	}
	if r.step("validated") != nil {
		return
	}
	if retained.OriginalAbsent && retained.DisplacedAbsent {
		if !r.parentsCurrent(source, parents, parts, false, true, true) || !r.currentLive(parent, leaf, nil, "", 0) {
			return
		}
		result.Status, failure = putBackRestoreRestored, nil
		return
	}
	state, err := r.preparations.snapshots.state.Open(".")
	if err != nil {
		return
	}
	defer state.Close()
	if snapshotPrivate(state, true) != nil {
		return
	}
	for _, pinned := range parents {
		st, statErr := state.Stat()
		if statErr != nil || os.SameFile(st, pinned.info) {
			return
		}
	}
	if err := unix.Mkdirat(int(state.Fd()), putBackRestoreDirectory, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return
	}
	history, err := snapshotOpenAt(state, putBackRestoreDirectory, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return
	}
	defer history.Close()
	if snapshotPrivate(history, true) != nil || r.sync(state) != nil || r.sync(history) != nil {
		return
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return
	}
	result.Attempt = "restore-" + hex.EncodeToString(random[:])
	if unix.Mkdirat(int(history.Fd()), result.Attempt, 0o700) != nil {
		return
	}
	attempt, err := snapshotOpenAt(history, result.Attempt, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return
	}
	defer attempt.Close()
	if snapshotPrivate(attempt, true) != nil || r.sync(history) != nil || r.step("attempt-created") != nil {
		return
	}
	raw, err := json.Marshal(putBackRestoreManifest{ref.binding, ref.digest})
	if err != nil || r.writePrivate(attempt, "manifest", raw) != nil || r.sync(attempt) != nil || r.step("manifest-synced") != nil {
		return
	}
	var staged *os.File
	var stagedAccess access
	if !retained.OriginalAbsent {
		staged, err = snapshotOpenAt(attempt, "original", unix.O_RDWR|unix.O_CREAT|unix.O_EXCL, 0o600)
		if err != nil {
			return
		}
		defer staged.Close()
		if snapshotPrivate(staged, false) != nil {
			return
		}
		if _, err := staged.Write(retained.Original); err != nil {
			return
		}
		// Replacing an existing file preserves its entire current access. When
		// restoring into absence, the new daemon-owned file stays private 0600.
		if live != nil && liveAccess.give(staged) != nil {
			return
		}
		stagedAccess, err = accessOf(staged)
		if err != nil {
			return
		}
		if r.sync(staged) != nil || r.sync(attempt) != nil || r.step("original-synced") != nil {
			return
		}
	}
	if live != nil {
		// Retain the actual inode before any public name can be removed. A
		// writer holding an open descriptor continues writing this private
		// inode, never the newly restored inode. Cross-device retention refuses.
		link := r.linkFn
		if link == nil {
			link = unix.Linkat
		}
		// Even an error may follow a completed link on a remote filesystem.
		// Do not claim the live inode was unaffected or authorize cleanup.
		result.Status = putBackRestoreRecoveryRequired
		if link(int(parent.Fd()), leaf, int(attempt.Fd()), "retained-displaced", 0) != nil {
			return
		}
		result.RetentionLinked = true
		if r.step("displaced-linked") != nil {
			return
		}
		if !r.retainedLive(attempt, live, current, liveAccess) || r.sync(live) != nil || r.sync(attempt) != nil || r.step("displaced-retained") != nil {
			return
		}
	}
	if r.step("before-mutation") != nil {
		return
	}
	if !r.privateAttemptCurrent(state, history, attempt, result.Attempt) || !r.attemptEvidenceCurrent(attempt, raw, retained.OriginalAbsent, retained.DisplacedAbsent, false) ||
		!r.parentsCurrent(source, parents, parts, false, retained.OriginalAbsent, retained.DisplacedAbsent) ||
		!r.currentLive(parent, leaf, live, current, 2) {
		return
	}
	if live != nil {
		now, err := accessOf(live)
		if err != nil || now != liveAccess || !r.retainedLive(attempt, live, current, liveAccess) {
			return
		}
	}
	if staged != nil {
		a, err := accessOf(staged)
		if err != nil || a != stagedAccess || !r.stagedCurrent(attempt, staged, retained.Original) {
			return
		}
	}
	// Preparations are independently verified again at the mutation boundary.
	if _, err := r.preparations.read(ref, original, scope, w, current); err != nil {
		return
	}
	rename := r.renameFn
	if rename == nil {
		rename = unix.Renameat2
	}
	// An error response alone cannot establish non-execution (for example on
	// a remote filesystem). Preserve uncertainty even when success is unknown.
	result.Status = putBackRestoreUncertain
	switch {
	case retained.OriginalAbsent:
		err = rename(int(parent.Fd()), leaf, int(attempt.Fd()), "displaced", unix.RENAME_NOREPLACE)
	case retained.DisplacedAbsent:
		err = rename(int(attempt.Fd()), "original", int(parent.Fd()), leaf, unix.RENAME_NOREPLACE)
	default:
		err = rename(int(attempt.Fd()), "original", int(parent.Fd()), leaf, unix.RENAME_EXCHANGE)
	}
	if err != nil {
		return
	}
	result.Mutated, result.Status = true, putBackRestoreUncertain
	if r.step("mutated") != nil || r.sync(attempt) != nil || r.sync(parent) != nil || r.sync(history) != nil || r.step("namespace-synced") != nil {
		return
	}
	if !r.privateAttemptCurrent(state, history, attempt, result.Attempt) || !r.attemptEvidenceCurrent(attempt, raw, retained.OriginalAbsent, retained.DisplacedAbsent, true) ||
		!r.parentsCurrent(source, parents, parts, true, retained.OriginalAbsent, retained.DisplacedAbsent) {
		return
	}
	if retained.OriginalAbsent {
		if !r.currentLive(parent, leaf, nil, "", 0) {
			return
		}
	} else if !r.currentLive(parent, leaf, staged, w.was, 1) {
		return
	}
	if staged != nil {
		a, err := accessOf(staged)
		if err != nil || a != stagedAccess {
			return
		}
	}
	if live != nil {
		movedName := "original"
		if retained.OriginalAbsent {
			movedName = "displaced"
		}
		if !r.namedSame(attempt, movedName, live) || !r.retainedLive(attempt, live, current, liveAccess) || r.sync(live) != nil {
			return
		}
	}
	if _, err := r.preparations.read(ref, original, scope, w, current); err != nil {
		return
	}
	if r.step("verified") != nil {
		return
	}
	result.Status, failure = putBackRestoreRestored, nil
	return
}

func (r *putBackRestore) writePrivate(dir *os.File, name string, raw []byte) error {
	f, err := snapshotOpenAt(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return errPutBackRestore
	}
	defer f.Close()
	if snapshotPrivate(f, false) != nil {
		return errPutBackRestore
	}
	if _, err := f.Write(raw); err != nil {
		return errPutBackRestore
	}
	return r.sync(f)
}

func (r *putBackRestore) pinParents(source *os.Root, parts []string) ([]putBackRestoreParent, error) {
	root, err := source.Open(".")
	if err != nil {
		return nil, errPutBackRestore
	}
	var parents []putBackRestoreParent
	f := root
	for i := 0; i < len(parts); i++ {
		if i > 0 {
			f, err = snapshotOpenAt(parents[i-1].file, parts[i-1], unix.O_RDONLY|unix.O_DIRECTORY, 0)
			if err != nil {
				break
			}
		}
		var st os.FileInfo
		var a access
		var names []string
		if !r.preparations.owned(f, true) {
			err = errPutBackRestore
		} else {
			st, err = f.Stat()
			if err == nil {
				a, err = accessOf(f)
			}
			if err == nil {
				names, err = putBackRestoreNames(f)
			}
		}
		if err != nil {
			f.Close()
			break
		}
		parents = append(parents, putBackRestoreParent{f, st, a, names})
	}
	if err != nil {
		for _, parent := range parents {
			parent.file.Close()
		}
		return nil, errPutBackRestore
	}
	return parents, nil
}

func putBackRestoreNames(dir *os.File) ([]string, error) {
	reader, err := snapshotOpenAt(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, errPutBackRestore
	}
	defer reader.Close()
	names, err := reader.Readdirnames(4097)
	if err != nil && err != io.EOF || len(names) > 4096 {
		return nil, errPutBackRestore
	}
	sort.Strings(names)
	return names, nil
}

func (r *putBackRestore) parentsCurrent(source *os.Root, parents []putBackRestoreParent, parts []string, after, originalAbsent, displacedAbsent bool) bool {
	for i, parent := range parents {
		var f *os.File
		var err error
		if i == 0 {
			f, err = source.Open(".")
		} else {
			f, err = snapshotOpenAt(parents[i-1].file, parts[i-1], unix.O_RDONLY|unix.O_DIRECTORY, 0)
		}
		if err != nil {
			return false
		}
		st, err := f.Stat()
		a, accessErr := accessOf(f)
		names, namesErr := putBackRestoreNames(f)
		owned := r.preparations.owned(f, true)
		f.Close()
		if err != nil || accessErr != nil || namesErr != nil || !owned || !os.SameFile(st, parent.info) || a != parent.access {
			return false
		}
		want := append([]string{}, parent.names...)
		if after && i == len(parents)-1 && originalAbsent != displacedAbsent {
			leaf := parts[len(parts)-1]
			if originalAbsent {
				for j, name := range want {
					if name == leaf {
						want = append(want[:j], want[j+1:]...)
						break
					}
				}
			} else {
				want = append(want, leaf)
				sort.Strings(want)
			}
		}
		if !slices.Equal(names, want) {
			return false
		}
	}
	return true
}

func (r *putBackRestore) currentLive(parent *os.File, leaf string, pinned *os.File, expected string, links uint64) bool {
	f, err := snapshotOpenAt(parent, leaf, unix.O_RDONLY, 0)
	if pinned == nil {
		if f != nil {
			f.Close()
		}
		return expected == "" && errors.Is(err, os.ErrNotExist)
	}
	if err != nil {
		return false
	}
	defer f.Close()
	if !r.sameOwned(f, pinned) {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || uint64(sys.Nlink) != links {
		return false
	}
	raw, err := putBackRestoreBytes(f)
	return err == nil && versionOf(string(raw)) == expected
}

func putBackRestoreBytes(f *os.File) ([]byte, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, errPutBackRestore
	}
	raw, err := io.ReadAll(io.LimitReader(f, FileMax+1))
	if err != nil || len(raw) > FileMax {
		return nil, errPutBackRestore
	}
	return raw, nil
}

func (r *putBackRestore) sameOwned(a, b *os.File) bool {
	x, err := a.Stat()
	y, otherErr := b.Stat()
	return err == nil && otherErr == nil && os.SameFile(x, y) && r.preparations.owned(a, false) && r.preparations.owned(b, false)
}

func (r *putBackRestore) namedSame(dir *os.File, name string, pinned *os.File) bool {
	f, err := snapshotOpenAt(dir, name, unix.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	return r.sameOwned(f, pinned)
}

func (r *putBackRestore) retainedLive(attempt *os.File, live *os.File, current string, expectedAccess access) bool {
	if !r.namedSame(attempt, "retained-displaced", live) {
		return false
	}
	a, err := accessOf(live)
	return err == nil && a == expectedAccess && r.currentLive(attempt, "retained-displaced", live, current, 2)
}

func (r *putBackRestore) stagedCurrent(attempt *os.File, staged *os.File, original []byte) bool {
	if !r.currentLive(attempt, "original", staged, versionOf(string(original)), 1) {
		return false
	}
	raw, err := putBackRestoreBytes(staged)
	return err == nil && bytes.Equal(raw, original)
}

func (r *putBackRestore) attemptEvidenceCurrent(attempt *os.File, manifest []byte, originalAbsent, displacedAbsent, after bool) bool {
	raw, err := snapshotReadFile(attempt, "manifest", true)
	if err != nil || !bytes.Equal(raw, manifest) {
		return false
	}
	names, err := putBackRestoreNames(attempt)
	if err != nil {
		return false
	}
	want := []string{"manifest"}
	if !displacedAbsent {
		want = append(want, "retained-displaced")
	}
	if !originalAbsent && (!after || !displacedAbsent) {
		want = append(want, "original")
	}
	if after && originalAbsent {
		want = append(want, "displaced")
	}
	sort.Strings(want)
	return slices.Equal(names, want)
}

func (r *putBackRestore) privateAttemptCurrent(state, history, attempt *os.File, name string) bool {
	if snapshotPrivate(state, true) != nil || snapshotPrivate(history, true) != nil || snapshotPrivate(attempt, true) != nil {
		return false
	}
	stateNow, err := r.preparations.snapshots.state.Open(".")
	if err != nil {
		return false
	}
	defer stateNow.Close()
	historyNow, err := snapshotOpenAt(stateNow, putBackRestoreDirectory, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return false
	}
	defer historyNow.Close()
	attemptNow, err := snapshotOpenAt(historyNow, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return false
	}
	defer attemptNow.Close()
	for _, pair := range [][2]*os.File{{state, stateNow}, {history, historyNow}, {attempt, attemptNow}} {
		a, err := pair[0].Stat()
		b, otherErr := pair[1].Stat()
		if err != nil || otherErr != nil || !os.SameFile(a, b) || snapshotPrivate(pair[1], true) != nil {
			return false
		}
	}
	return true
}
