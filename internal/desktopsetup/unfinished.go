package desktopsetup

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/yousan/hataori/internal/nativehttp"
)

// The files an earlier desktop build left when its setup form was opened and
// closed without finishing: the main database was created for the form, then
// nothing was committed. Anything else in the root is unknown work.
const unfinishedProvenance = "desktop.setup-database"
const unfinishedMagic = "hataori desktop setup database v1\n"
const unfinishedStamp = "20060102-150405"

var unfinishedState = map[string]bool{
	unfinishedProvenance:               true,
	unfinishedProvenance + "-complete": true,
	"hataori.db":                       true,
	"lock":                             true,
	"native-http.lock":                 true,
	"native-http.json":                 true,
}

// SetAsideUnfinished moves an app default whose setup never finished to a
// sibling directory with a dated name and returns that path. It deletes
// nothing. It recognizes only a root that holds exactly what the unfinished
// setup of an earlier build leaves: an empty config directory (no
// configuration) and a state directory of the known files with the setup
// provenance marker (no registered selection, no desktop launcher state). A
// root with anything else, one held by a running process, or one that cannot
// be inspected is left untouched and ("", nil) is returned; the caller's own
// refusal then applies as before.
func SetAsideUnfinished(path string, now time.Time) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if !unfinished(abs) {
		return "", nil
	}
	parent, err := CreateRoot(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	defer parent.Close()
	// Hold the same locks the daemon takes while the directory moves, and
	// check again under them so a start in between is never moved.
	root, err := nativehttp.OpenPrivateRoot(abs)
	if err != nil {
		return "", nil
	}
	defer root.Close()
	state, err := nativehttp.OpenPrivateDir(root, "state", false)
	if err != nil {
		return "", nil
	}
	defer state.Close()
	for _, name := range []string{"lock", "native-http.lock"} {
		f, err := nativehttp.OpenPrivateFile(state, name, os.O_RDWR)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", nil
		}
		defer f.Close()
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return "", nil
		}
	}
	if !unfinished(abs) {
		return "", nil
	}
	// The name must still be the directory that was checked and locked.
	base := filepath.Base(abs)
	named, err := parent.Lstat(base)
	held, heldErr := root.Stat(".")
	if err != nil || heldErr != nil || !os.SameFile(named, held) {
		return "", nil
	}
	stamp := now.UTC().Format(unfinishedStamp)
	for n := 1; n < 1000; n++ {
		name := base + ".unfinished-" + stamp
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		if _, err := parent.Lstat(name); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if err := parent.Rename(base, name); err != nil {
			return "", err
		}
		return filepath.Join(parent.Name(), name), nil
	}
	return "", nil
}

func unfinished(path string) bool {
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return false
	}
	r, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return false
	}
	defer r.Close()
	top, err := fs.ReadDir(r.FS(), ".")
	if err != nil {
		return false
	}
	for _, e := range top {
		if e.Name() != "config" && e.Name() != "state" {
			return false
		}
	}
	if !plainDir(r, "config") || !plainDir(r, "state") {
		return false
	}
	if entries, err := fs.ReadDir(r.FS(), "config"); err != nil || len(entries) != 0 {
		return false
	}
	entries, err := fs.ReadDir(r.FS(), "state")
	if err != nil {
		return false
	}
	for _, e := range entries {
		info, err := r.Lstat("state/" + e.Name())
		if !unfinishedState[e.Name()] || err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	state, err := nativehttp.OpenPrivateDir(r, "state", false)
	if err != nil {
		return false
	}
	defer state.Close()
	for _, name := range []string{unfinishedProvenance, unfinishedProvenance + "-complete"} {
		if !markerIs(state, name, name == unfinishedProvenance) {
			return false
		}
	}
	return true
}

func plainDir(r *os.Root, name string) bool {
	info, err := r.Lstat(name)
	return err == nil && info.IsDir()
}

// markerIs reports whether the marker holds the setup magic. A missing marker
// is acceptable unless it is required.
func markerIs(state *os.Root, name string, required bool) bool {
	f, err := nativehttp.OpenPrivateFile(state, name, os.O_RDONLY)
	if os.IsNotExist(err) {
		return !required
	}
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 128))
	return err == nil && string(b) == unfinishedMagic
}
