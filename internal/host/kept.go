package host

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// The records a removed thread's sessions keep are compressed in place:
// KeptRecords of the state directory become their CompressedSuffix form,
// and every reader that can reach such a session reads either form
// (ReadKept). A reopen puts them back as they were (ExpandKept), so that the
// host and the runner append to them again.
//
// Each file is written whole to PartSuffix beside it, synced, and renamed
// into place before the other form is removed: a crash at any point leaves
// the original, its complete compressed form, or both, and the next
// CompressKept or ExpandKept finishes from there. When both are there, the
// original is the one that counts: it is never removed before the other
// form is complete, and only a reopen's own appends make them differ.

// KeptRecords are the files of a session's state directory that are
// compressed when its thread is removed.
var KeptRecords = []string{EventsFile, TerminalLog}

const (
	// CompressedSuffix names a kept record's compressed form.
	CompressedSuffix = ".gz"
	// PartSuffix names a form being written, before its rename.
	PartSuffix = ".part"
)

// ReadKept returns the content of the file at path or, where it is not,
// of its compressed form beside it. An error that neither is there is the
// one of path.
func ReadKept(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return b, err
	}
	b, gerr := readCompressed(path + CompressedSuffix)
	if errors.Is(gerr, fs.ErrNotExist) {
		// A reopen may have put it back meanwhile.
		if b, err2 := os.ReadFile(path); err2 == nil {
			return b, nil
		}
		return nil, err
	}
	return b, gerr
}

func readCompressed(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("host: %s: %w", path, err)
	}
	defer zr.Close()
	b, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("host: %s: %w", path, err)
	}
	return b, nil
}

// CompressKept compresses the KeptRecords of the state directory dir in
// place. A record compressed already, or never written, is left as it is.
// No host may run in dir: it would go on writing to the removed original.
func CompressKept(dir string) error {
	for _, name := range KeptRecords {
		if err := compressKept(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// ExpandKept puts the KeptRecords of the state directory dir back as they
// were before CompressKept. A record not compressed is left as it is.
func ExpandKept(dir string) error {
	for _, name := range KeptRecords {
		if err := expandKept(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func compressKept(path string) error {
	gz := path + CompressedSuffix
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		// Compressed already, or never written: only a part that a crash
		// left is cleared.
		return removeParts(path, gz)
	}
	if err != nil {
		return fmt.Errorf("host: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("host: %s is not a regular file: it is not compressed", path)
	}
	// Any compressed form beside it is written again from the original,
	// which counts.
	err = writeWhole(gz, st.Mode().Perm(), func(w io.Writer) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		zw := gzip.NewWriter(w)
		if _, err := io.Copy(zw, f); err != nil {
			return err
		}
		return zw.Close()
	})
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("host: %w", err)
	}
	return syncDir(filepath.Dir(path))
}

func expandKept(path string) error {
	gz := path + CompressedSuffix
	_, err := os.Lstat(path)
	if err == nil {
		// The original is there, and counts: a compressed form beside it
		// is what a crash left.
		if err := os.Remove(gz); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("host: %w", err)
		}
		if err := removeParts(path, gz); err != nil {
			return err
		}
		return syncDir(filepath.Dir(path))
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("host: %w", err)
	}
	st, err := os.Lstat(gz)
	if errors.Is(err, fs.ErrNotExist) {
		return removeParts(path, gz)
	}
	if err != nil {
		return fmt.Errorf("host: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("host: %s is not a regular file: it is not expanded", gz)
	}
	err = writeWhole(path, st.Mode().Perm(), func(w io.Writer) error {
		f, err := os.Open(gz)
		if err != nil {
			return err
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, zr); err != nil {
			return err
		}
		return zr.Close()
	})
	if err != nil {
		return err
	}
	if err := os.Remove(gz); err != nil {
		return fmt.Errorf("host: %w", err)
	}
	return syncDir(filepath.Dir(path))
}

// writeWhole writes dst through fill to its part beside it, syncs it and
// renames it to dst, so that dst is either as it was or whole.
func writeWhole(dst string, perm fs.FileMode, fill func(io.Writer) error) error {
	part := dst + PartSuffix
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, perm)
	if err != nil {
		return fmt.Errorf("host: %w", err)
	}
	err = fill(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		os.Remove(part)
		return fmt.Errorf("host: writing %s: %w", dst, err)
	}
	return syncDir(filepath.Dir(dst))
}

// removeParts removes the parts of path and gz that a crash left.
func removeParts(path, gz string) error {
	for _, p := range []string{path + PartSuffix, gz + PartSuffix} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("host: %w", err)
		}
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("host: %w", err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("host: %w", err)
	}
	return nil
}
