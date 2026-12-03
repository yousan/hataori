package supervisor

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const errPutBackPreparation = refusal("the private put-back preparation cannot be verified")

// putBackPreparations retains recovery facts only. It never restores, removes,
// releases or authorizes anything. The caller must authenticate scope/path,
// supply a verified original reference and serialize with scope file writers.
// Its state/source roots have exactly fileSnapshots' daemon-ownership and
// Linux effective-ACL restrictions; same-UID hostile writers are not isolated.
// A later restore must independently check approval, ownership and live content.
// Live ownership is checked on successful preparation, not certified forever by
// the record: recovery after any error/crash reads retained version facts only.
type putBackPreparations struct {
	snapshots      *fileSnapshots
	hook           func(string) error
	syncFn         func(*os.File) error      // failure injection; nil uses File.Sync
	ownershipCheck func(*os.File, bool) bool // additional refusal injection, never grants ownership
}

type putBackBinding struct {
	Original       snapshotBinding
	OriginalDigest string
	Current        string // empty is absence, distinct from an empty file hash
}

type putBackRecord struct {
	Binding         putBackBinding
	DisplacedDigest string
}

type putBackRef struct {
	binding putBackBinding
	digest  string
}

type putBackContents struct {
	Original        []byte
	OriginalAbsent  bool
	Displaced       []byte
	DisplacedAbsent bool
}

func (b putBackBinding) valid() bool {
	return b.Original.valid() && snapshotBinding{b.Original.Scope, b.Original.Path, b.Current}.valid() &&
		snapshotBinding{b.Original.Scope, b.Original.Path, b.OriginalDigest}.valid() && b.OriginalDigest != ""
}

func (b putBackBinding) name() string {
	raw, _ := json.Marshal(b)
	return versionOf(string(raw)) + ".put-back"
}

func (p *putBackPreparations) step(at string) error {
	if p.hook != nil {
		return p.hook(at)
	}
	return nil
}

func (p *putBackPreparations) sync(f *os.File) error {
	if p.syncFn != nil {
		return p.syncFn(f)
	}
	return f.Sync()
}

// prepare reuses snapshot storage for both versions. A complete canonical
// record contains only their bound identities. No reference escapes before
// exclusive publication, directory sync and readback of the record AND both
// snapshots. Private scratch links are retained, never cleaned up implicitly.
func (p *putBackPreparations) prepare(source *os.Root, original snapshotRef, scope string, w placing, current string) (putBackRef, error) {
	b := putBackBinding{snapshotBinding{scope, w.path, w.was}, original.digest, current}
	if !b.valid() || original.binding != b.Original {
		return putBackRef{}, errPutBackPreparation
	}
	if _, _, err := p.snapshots.read(original, scope, w); err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if !p.current(source, w.path, current) {
		return putBackRef{}, errPutBackPreparation
	}
	if p.step("current-checked") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	dir, err := p.snapshots.open(true)
	if err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	defer dir.Close()
	if p.sync(dir) != nil || p.step("directory-synced") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if raw, err := snapshotReadFile(dir, b.name(), true); err == nil {
		ref, err := verifyPutBack(raw, b)
		if err != nil {
			return putBackRef{}, errPutBackPreparation
		}
		if _, err = p.read(ref, original, scope, w, current); err != nil || !p.current(source, w.path, current) {
			return putBackRef{}, errPutBackPreparation
		}
		return ref, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return putBackRef{}, errPutBackPreparation
	}
	// Prefix snapshot boundaries so tests distinguish them from record steps.
	storage := *p.snapshots
	storage.hook = func(at string) error { return p.step("displaced-" + at) }
	displaced, err := storage.prepare(source, scope, placing{path: w.path, was: current})
	if err != nil || p.step("displaced-prepared") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	raw, err := json.Marshal(putBackRecord{b, displaced.digest})
	if err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	fh, err := snapshotOpenAt(dir, ".put-back-preparing-"+hex.EncodeToString(random[:]), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	defer fh.Close()
	if snapshotPrivate(fh, false) != nil || p.step("temp-created") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	mid := len(raw) / 2
	if _, err = fh.Write(raw[:mid]); err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if p.step("temp-partial") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if _, err = fh.Write(raw[mid:]); err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if p.step("temp-written") != nil || p.sync(fh) != nil || p.step("temp-synced") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if err = unix.Linkat(int(dir.Fd()), fh.Name(), int(dir.Fd()), b.name(), 0); err != nil && !errors.Is(err, os.ErrExist) {
		return putBackRef{}, errPutBackPreparation
	}
	if p.step("published") != nil || p.sync(dir) != nil || p.step("publication-synced") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	published, err := snapshotReadFile(dir, b.name(), true)
	if err != nil || !bytes.Equal(raw, published) {
		return putBackRef{}, errPutBackPreparation
	}
	ref, err := verifyPutBack(published, b)
	if err != nil {
		return putBackRef{}, errPutBackPreparation
	}
	if _, err = p.read(ref, original, scope, w, current); err != nil || !p.current(source, w.path, current) || p.step("verified") != nil {
		return putBackRef{}, errPutBackPreparation
	}
	return ref, nil
}

// read needs no source access. Recovery can verify both retained versions even
// after the live file changes; that never grants permission to restore it.
func (p *putBackPreparations) read(ref putBackRef, original snapshotRef, scope string, w placing, current string) (putBackContents, error) {
	b := putBackBinding{snapshotBinding{scope, w.path, w.was}, original.digest, current}
	if !b.valid() || original.binding != b.Original || ref.binding != b || ref.digest == "" {
		return putBackContents{}, errPutBackPreparation
	}
	dir, err := p.snapshots.open(false)
	if err != nil {
		return putBackContents{}, errPutBackPreparation
	}
	defer dir.Close()
	raw, err := snapshotReadFile(dir, b.name(), true)
	if err != nil {
		return putBackContents{}, errPutBackPreparation
	}
	verified, err := verifyPutBack(raw, b)
	if err != nil || verified != ref {
		return putBackContents{}, errPutBackPreparation
	}
	var record putBackRecord
	if json.Unmarshal(raw, &record) != nil {
		return putBackContents{}, errPutBackPreparation
	}
	before, absent, err := p.snapshots.read(original, scope, w)
	if err != nil {
		return putBackContents{}, errPutBackPreparation
	}
	displacedRef := snapshotRef{snapshotBinding{scope, w.path, current}, record.DisplacedDigest}
	displaced, displacedAbsent, err := p.snapshots.read(displacedRef, scope, placing{path: w.path, was: current})
	// A publisher may have died immediately after linking the record. Sync it
	// here before accepting recovery, even if no original success was returned.
	if err != nil || p.sync(dir) != nil {
		return putBackContents{}, errPutBackPreparation
	}
	return putBackContents{before, absent, displaced, displacedAbsent}, nil
}

func verifyPutBack(raw []byte, b putBackBinding) (putBackRef, error) {
	var record putBackRecord
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !b.valid() || d.Decode(&record) != nil || record.Binding != b || record.DisplacedDigest == "" ||
		!(snapshotBinding{b.Original.Scope, b.Original.Path, record.DisplacedDigest}).valid() {
		return putBackRef{}, errPutBackPreparation
	}
	canonical, err := json.Marshal(record)
	if err != nil || !bytes.Equal(canonical, raw) {
		return putBackRef{}, errPutBackPreparation
	}
	return putBackRef{b, versionOf(string(raw))}, nil
}

func putBackCurrent(source *os.Root, path, expected string) bool {
	return (&putBackPreparations{}).current(source, path, expected)
}

func (p *putBackPreparations) current(source *os.Root, path, expected string) bool {
	content, absent, err := p.source(source, path)
	return err == nil && absent == (expected == "") && (absent || versionOf(string(content)) == expected)
}

// Unlike ordinary snapshot capture, preparation also requires explicit source
// ownership. Every directory is pinned and opened without following a link.
func (p *putBackPreparations) source(source *os.Root, path string) ([]byte, bool, error) {
	parts, err := filePath(path)
	if err != nil {
		return nil, false, errPutBackPreparation
	}
	at, err := source.Open(".")
	if err != nil {
		return nil, false, errPutBackPreparation
	}
	defer func() { at.Close() }()
	if !p.owned(at, true) {
		return nil, false, errPutBackPreparation
	}
	for _, part := range parts[:len(parts)-1] {
		next, err := snapshotOpenAt(at, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if errors.Is(err, os.ErrNotExist) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, errPutBackPreparation
		}
		at.Close()
		at = next
		if !p.owned(at, true) {
			return nil, false, errPutBackPreparation
		}
	}
	fh, err := snapshotOpenAt(at, parts[len(parts)-1], unix.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, errPutBackPreparation
	}
	defer fh.Close()
	if !p.owned(fh, false) {
		return nil, false, errPutBackPreparation
	}
	raw, err := io.ReadAll(io.LimitReader(fh, FileMax+1))
	if err != nil || len(raw) > FileMax {
		return nil, false, errPutBackPreparation
	}
	return raw, false, nil
}

func (p *putBackPreparations) owned(f *os.File, directory bool) bool {
	return putBackOwned(f, directory) && (p.ownershipCheck == nil || p.ownershipCheck(f, directory))
}

func putBackOwned(f *os.File, directory bool) bool {
	st, err := f.Stat()
	if err != nil || !putBackStatOwned(st, directory) {
		return false
	}
	_, err = accessOf(f)
	return err == nil
}

func putBackStatOwned(st os.FileInfo, directory bool) bool {
	if st.IsDir() != directory || !directory && !st.Mode().IsRegular() {
		return false
	}
	sys, known := st.Sys().(*syscall.Stat_t)
	return known && sys != nil && int(sys.Uid) == os.Geteuid()
}
