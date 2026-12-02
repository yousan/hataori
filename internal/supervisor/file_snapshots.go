package supervisor

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const snapshotDirectory = "supervisor-snapshots"
const snapshotMax = 2*FileMax + 16<<10

const errSnapshot = refusal("the private before-content snapshot cannot be verified")

// fileSnapshots retains before-content only; it is not a writer or a journal.
// The caller supplies a trusted, private state root never given to a session,
// and a source root resolved for the authenticated scope. Roots must remain
// owned by the daemon: mode bits do not isolate hostile code with the same UID.
// Future integration must prepare before recording/placing the existing
// supervisor_writes entry, retain the returned reference for the entire hold,
// and still perform the journal's normal version check before any scope write.
// This helper neither authorizes nor performs a scope write or a restore.
//
// The current ACL reader is implemented only on Linux. Other platforms refuse
// preparation/readback until effective ACL privacy can be verified; mode bits
// alone are not sufficient on systems with inherited extended ACLs.
//
// No garbage collection is provided. Interrupted unpublished preparations may
// leave private scratch files; they are never accepted as published snapshots.
type fileSnapshots struct {
	state *os.Root
	hook  func(string) error // tests interrupt preparation at persistence boundaries
}

// snapshotBinding uses exactly the journal's path and was version: the empty
// version means absence, distinct from the SHA-256 of an existing empty file.
// A fresh hold with the same binding can reuse the same immutable bytes.
type snapshotBinding struct {
	Scope   string
	Path    string
	Version string
}

type snapshotRef struct {
	binding snapshotBinding
	digest  string // verifies the entire envelope, including its binding
}

type snapshotEnvelope struct {
	Binding snapshotBinding
	Absent  bool
	Content []byte
}

func (b snapshotBinding) valid() bool {
	if b.Scope == "" || !utf8.ValidString(b.Scope) || len(b.Scope) > 1024 || len(b.Path) > 4096 {
		return false
	}
	if _, err := filePath(b.Path); err != nil {
		return false
	}
	if b.Version == "" {
		return true
	}
	raw, err := hex.DecodeString(b.Version)
	return err == nil && len(raw) == 32 && strings.ToLower(b.Version) == b.Version
}

func (b snapshotBinding) name() string {
	raw, _ := json.Marshal(b)
	return versionOf(string(raw)) + ".snapshot"
}

func (s *fileSnapshots) step(name string) error {
	if s.hook != nil {
		return s.hook(name)
	}
	return nil
}

// prepare returns no reference until the complete bound bytes have been synced,
// published without replacing any prior snapshot, synced in the directory and
// read back. Repetition verifies the original instead of reading changed source
// content. All errors are deliberately free of paths, scope names and content.
func (s *fileSnapshots) prepare(source *os.Root, scope string, w placing) (snapshotRef, error) {
	b := snapshotBinding{scope, w.path, w.was}
	if !b.valid() {
		return snapshotRef{}, errSnapshot
	}
	dir, err := s.open(true)
	if err != nil {
		return snapshotRef{}, errSnapshot
	}
	defer dir.Close()
	if err = s.step("directory-synced"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if raw, err := snapshotReadFile(dir, b.name(), true); err == nil {
		// A preceding publisher may have died before syncing the directory.
		if dir.Sync() != nil {
			return snapshotRef{}, errSnapshot
		}
		return snapshotVerify(raw, b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return snapshotRef{}, errSnapshot
	}
	content, absent, err := snapshotSource(source, b.Path)
	if err != nil || absent != (b.Version == "") || !absent && versionOf(string(content)) != b.Version {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("source-read"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	raw, err := json.Marshal(snapshotEnvelope{b, absent, content})
	if err != nil || len(raw) > snapshotMax {
		return snapshotRef{}, errSnapshot
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return snapshotRef{}, errSnapshot
	}
	tmp := ".preparing-" + hex.EncodeToString(random[:])
	fh, err := snapshotOpenAt(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return snapshotRef{}, errSnapshot
	}
	defer fh.Close()
	if err = snapshotPrivate(fh, false); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("temp-created"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	// Split the write so tests can terminate with an actually partial envelope.
	mid := len(raw) / 2
	if _, err = fh.Write(raw[:mid]); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("temp-partial"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if _, err = fh.Write(raw[mid:]); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("temp-written"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = fh.Sync(); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("temp-synced"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	// Link is an exclusive, atomic publication of the already complete inode.
	// Never rename over an existing original, including another preparation's.
	if err = unix.Linkat(int(dir.Fd()), tmp, int(dir.Fd()), b.name(), 0); err != nil && !errors.Is(err, os.ErrExist) {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("published"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = dir.Sync(); err != nil {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("publication-synced"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	// Retain even the scratch link: no cleanup/reset authority is implicit here.
	published, err := snapshotReadFile(dir, b.name(), true)
	if err != nil {
		return snapshotRef{}, errSnapshot
	}
	ref, err := snapshotVerify(published, b)
	if err != nil || !bytes.Equal(published, raw) {
		return snapshotRef{}, errSnapshot
	}
	if err = s.step("verified"); err != nil {
		return snapshotRef{}, errSnapshot
	}
	return ref, nil
}

// read checks the caller's expected binding as well as the reference and bytes.
// Its absence flag must be used: an absent file and an empty file differ.
func (s *fileSnapshots) read(ref snapshotRef, scope string, w placing) ([]byte, bool, error) {
	b := snapshotBinding{scope, w.path, w.was}
	if !b.valid() || ref.binding != b || ref.digest == "" {
		return nil, false, errSnapshot
	}
	dir, err := s.open(false)
	if err != nil {
		return nil, false, errSnapshot
	}
	defer dir.Close()
	raw, err := snapshotReadFile(dir, b.name(), true)
	if err != nil {
		return nil, false, errSnapshot
	}
	verified, err := snapshotVerify(raw, b)
	if err != nil || verified != ref {
		return nil, false, errSnapshot
	}
	var envelope snapshotEnvelope
	if json.Unmarshal(raw, &envelope) != nil {
		return nil, false, errSnapshot
	}
	return envelope.Content, envelope.Absent, nil
}

func snapshotVerify(raw []byte, b snapshotBinding) (snapshotRef, error) {
	var e snapshotEnvelope
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&e) != nil || e.Binding != b || e.Absent != (b.Version == "") || e.Absent != (e.Content == nil) ||
		len(e.Content) > FileMax || e.Absent && len(e.Content) != 0 ||
		!e.Absent && versionOf(string(e.Content)) != b.Version {
		return snapshotRef{}, errSnapshot
	}
	// Require our canonical encoding (no duplicate keys or trailing values).
	canonical, err := json.Marshal(e)
	if err != nil || !bytes.Equal(canonical, raw) {
		return snapshotRef{}, errSnapshot
	}
	return snapshotRef{b, versionOf(string(raw))}, nil
}

func (s *fileSnapshots) open(create bool) (*os.File, error) {
	state, err := s.state.Open(".")
	if err != nil {
		return nil, errSnapshot
	}
	defer state.Close()
	if err = snapshotPrivate(state, true); err != nil {
		return nil, err
	}
	if create {
		if err = unix.Mkdirat(int(state.Fd()), snapshotDirectory, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errSnapshot
		}
	}
	dir, err := snapshotOpenAt(state, snapshotDirectory, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	if err = snapshotPrivate(dir, true); err == nil && create {
		err = state.Sync()
	}
	if err != nil {
		dir.Close()
		return nil, errSnapshot
	}
	return dir, nil
}

// The no-follow open is relative to one pinned directory and accepts one name.
// Unlike os.Root.OpenFile, it cannot follow even a link within the root.
func snapshotOpenAt(dir *os.File, name string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, mode)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func snapshotPrivate(f *os.File, directory bool) error {
	// acl_other.go cannot verify extended access. Refuse before reading any
	// source content or creating snapshot files on those platforms.
	if runtime.GOOS != "linux" {
		return errSnapshot
	}
	st, err := f.Stat()
	if err != nil || directory != st.IsDir() || !directory && !st.Mode().IsRegular() {
		return errSnapshot
	}
	a, err := accessOf(f)
	if err != nil || a.uid != os.Geteuid() || a.perm&0o077 != 0 || a.acl != "" {
		return errSnapshot
	}
	return nil
}

func snapshotReadFile(dir *os.File, name string, private bool) ([]byte, error) {
	fh, err := snapshotOpenAt(dir, name, unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	limit := FileMax
	if private {
		limit = snapshotMax
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > int64(limit) {
		return nil, errSnapshot
	}
	if private && snapshotPrivate(fh, false) != nil {
		return nil, errSnapshot
	}
	raw, err := io.ReadAll(io.LimitReader(fh, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return nil, errSnapshot
	}
	return raw, nil
}

func snapshotSource(source *os.Root, path string) ([]byte, bool, error) {
	parts, err := filePath(path)
	if err != nil {
		return nil, false, err
	}
	at, err := source.Open(".")
	if err != nil {
		return nil, false, err
	}
	defer func() { at.Close() }()
	for _, part := range parts[:len(parts)-1] {
		next, err := snapshotOpenAt(at, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if errors.Is(err, os.ErrNotExist) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		at.Close()
		at = next
	}
	content, err := snapshotReadFile(at, parts[len(parts)-1], false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	return content, false, err
}
