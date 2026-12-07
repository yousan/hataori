package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	heldReleaseHistoryName = "held-release-history"
	heldReleaseHeadPrefix  = "held-release-head-"
	heldReleaseMaxBytes    = 8 << 20
	heldReleaseMaxRequests = 2048
	heldReleaseMaxRecords  = 2*heldReleaseMaxRequests + 1
)

var errHeldReleaseLedger = errors.New("held release: private consumption history could not be verified or persisted")

// heldReleaseLedger is an unwired, append-only repository, not release or
// approval authority. The caller provides a dedicated private state root for
// one scope, never exposed to sessions. Its ownership/effective-ACL contract is
// the merged snapshotPrivate contract (currently Linux only). Same-UID hostile
// writers and filesystems without reliable flock/fsync are outside that contract.
// The caller must still authorize the human, prove literal display, and serialize
// live observation with any eventual operation. Fresh means consumption only.
//
// initialize is explicit and only creates history in an empty root. Missing,
// partial, corrupt or full history is never reset. No record/file is removed or
// overwritten. A torn append makes the repository refuse until independently
// reconciled; complete unsynced records are verified and synced before reuse.
// Immutable head witnesses independently retain each certified sequence/digest/
// length, so truncation at a complete frame boundary cannot hide a consumption.
type heldReleaseLedger struct {
	state  *os.Root
	scope  string
	hook   func(string) error
	syncFn func(*os.File) error
	// Optional tighter admission limits; these can never raise compiled bounds.
	maxBytes    int
	maxRequests int
}

type heldReleaseEntry struct {
	Version   int
	Scope     string
	Sequence  uint64
	Previous  string
	Operation string
	Request   heldContentRequest
}

type heldReleaseFrame struct {
	Entry  heldReleaseEntry
	Digest string
}

type heldReleaseHistory struct {
	paths    map[string]heldFreshnessState
	ids      map[string]heldContentRequest
	sequence uint64
	digest   string
	size     int
	heads    []heldReleaseHead
}

type heldReleaseHead struct {
	Sequence uint64
	Digest   string
	Size     int
}

func (h heldReleaseHead) name() string {
	return heldReleaseHeadPrefix + strconv.FormatUint(h.Sequence, 10)
}

func (l *heldReleaseLedger) step(at string) error {
	if l.hook != nil {
		return l.hook(at)
	}
	return nil
}

func (l *heldReleaseLedger) sync(f *os.File) error {
	if l.syncFn != nil {
		return l.syncFn(f)
	}
	return f.Sync()
}

func (l *heldReleaseLedger) initialize(ctx context.Context) error {
	return l.locked(ctx, true, func(*os.File, *os.File, heldReleaseHistory) error { return nil })
}

// admit retains every request identity, even one superseded before consumption.
// Identical admission is replay, never a new revision. IDs cannot be reused for
// another path/revision/hash. Revisions increase monotonically within each path.
// Admission also reserves byte room for the consume frame of the new request and
// of every other path's unconsumed current request, so the byte bound refuses new
// admission instead of stranding a request admitted earlier.
func (l *heldReleaseLedger) admit(ctx context.Context, request heldContentRequest) (bool, error) {
	replay := false
	err := l.locked(ctx, false, func(dir, f *os.File, history heldReleaseHistory) error {
		if !l.validRequest(request) {
			return errHeldReleaseLedger
		}
		if prior, ok := history.ids[request.ID]; ok {
			if prior != request {
				return errHeldReleaseLedger
			}
			replay = true
			return nil
		}
		limit := heldReleaseMaxRequests
		if l.maxRequests > 0 {
			limit = min(limit, l.maxRequests)
		}
		if len(history.ids) >= limit {
			return errHeldReleaseLedger
		}
		if prior, ok := history.paths[request.Path]; ok && request.Revision <= prior.Current.Revision {
			return errHeldReleaseLedger
		}
		reserve, err := l.consumeRoom(request)
		if err != nil {
			return err
		}
		for path, state := range history.paths {
			// A replaced current request can no longer be consumed, so the
			// new request's reservation takes the place of its own.
			if path == request.Path || slices.Contains(state.Consumed, state.Current) {
				continue
			}
			room, err := l.consumeRoom(state.Current)
			if err != nil {
				return err
			}
			reserve += room
		}
		return l.append(ctx, dir, f, history, "request", request, reserve)
	})
	if err != nil {
		return false, errHeldReleaseLedger
	}
	return replay, nil
}

func (l *heldReleaseLedger) consume(ctx context.Context, request heldContentRequest, observed heldContentObservation) (heldFreshnessResult, error) {
	result := heldContentRefused
	err := l.locked(ctx, false, func(dir, f *os.File, history heldReleaseHistory) error {
		if !l.validRequest(request) || history.ids[request.ID] != request {
			return errHeldReleaseLedger
		}
		state, ok := history.paths[request.Path]
		if !ok {
			return errHeldReleaseLedger
		}
		_, reduced := reduceHeldFreshness(state, request, observed)
		if reduced == heldContentRefused {
			return errHeldReleaseLedger
		}
		if reduced == heldContentFresh {
			if err := l.append(ctx, dir, f, history, "consume", request, 0); err != nil {
				return err
			}
		}
		result = reduced
		return nil
	})
	if err != nil {
		return heldContentRefused, errHeldReleaseLedger
	}
	return result, nil
}

// inspect returns verified history even when new admission has reached a bound.
// It is private recovery information and must not be rendered as conversation text.
func (l *heldReleaseLedger) inspect(ctx context.Context, path string) (heldFreshnessState, error) {
	var out heldFreshnessState
	err := l.locked(ctx, false, func(_ *os.File, _ *os.File, h heldReleaseHistory) error {
		var ok bool
		out, ok = h.paths[path]
		if !ok {
			return errHeldReleaseLedger
		}
		out.Consumed = slices.Clone(out.Consumed)
		return nil
	})
	if err != nil {
		return heldFreshnessState{}, errHeldReleaseLedger
	}
	return out, nil
}

func (l *heldReleaseLedger) validRequest(r heldContentRequest) bool {
	return r.valid() && r.Scope == l.scope && len(r.ID) <= 1024 && utf8.ValidString(r.ID) &&
		(snapshotBinding{r.Scope, r.Path, r.DisplayedHash}).valid()
}

// Every operation opens its own descriptor and holds the same inode's flock
// across read, reduction, append, sync and verification, including across ledger
// objects/processes. This file is never renamed/replaced, so the lock is stable.
func (l *heldReleaseLedger) locked(ctx context.Context, create bool, use func(*os.File, *os.File, heldReleaseHistory) error) error {
	if ctx == nil || ctx.Err() != nil || l.state == nil || l.scope == "" || !utf8.ValidString(l.scope) || len(l.scope) > 1024 {
		return errHeldReleaseLedger
	}
	dir, err := l.state.Open(".")
	if err != nil {
		return errHeldReleaseLedger
	}
	defer dir.Close()
	if snapshotPrivate(dir, true) != nil {
		return errHeldReleaseLedger
	}
	f, err := snapshotOpenAt(dir, heldReleaseHistoryName, unix.O_RDWR|unix.O_APPEND, 0)
	created := false
	if errors.Is(err, os.ErrNotExist) && create {
		// An unknown file is evidence that this is not an empty new repository.
		names, readErr := dir.Readdirnames(1)
		if len(names) != 0 || readErr != io.EOF {
			return errHeldReleaseLedger
		}
		f, err = snapshotOpenAt(dir, heldReleaseHistoryName, unix.O_RDWR|unix.O_APPEND|unix.O_CREAT|unix.O_EXCL, 0o600)
		created = err == nil
		if errors.Is(err, os.ErrExist) {
			f, err = snapshotOpenAt(dir, heldReleaseHistoryName, unix.O_RDWR|unix.O_APPEND, 0)
		}
	}
	if err != nil {
		return errHeldReleaseLedger
	}
	defer f.Close()
	if !heldReleasePrivateFile(f) {
		return errHeldReleaseLedger
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return errHeldReleaseLedger
		}
		if l.step("lock-contended") != nil {
			return errHeldReleaseLedger
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errHeldReleaseLedger
		case <-timer.C:
		}
	}
	defer unix.Flock(int(f.Fd()), unix.LOCK_UN)
	if ctx.Err() != nil || !heldReleasePrivateFile(f) || snapshotPrivate(dir, true) != nil {
		return errHeldReleaseLedger
	}
	if created {
		empty := heldReleaseHistory{}
		if err := l.append(ctx, dir, f, empty, "init", heldContentRequest{}, 0); err != nil {
			return errHeldReleaseLedger
		}
	}
	history, err := l.load(f)
	// A prior caller may have died after writing a complete frame. Sync both
	// file and directory before accepting that history, including on replay.
	if err != nil || l.sync(f) != nil || l.sync(dir) != nil || l.certify(dir, history) != nil || ctx.Err() != nil || l.step("loaded") != nil {
		return errHeldReleaseLedger
	}
	if err := use(dir, f, history); err != nil || ctx.Err() != nil {
		return errHeldReleaseLedger
	}
	return nil
}

func heldReleasePrivateFile(f *os.File) bool {
	if snapshotPrivate(f, false) != nil {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && sys != nil && sys.Nlink == 1
}

func heldReleaseEncode(entry heldReleaseEntry) (heldReleaseFrame, []byte, error) {
	payload, err := json.Marshal(entry)
	if err != nil {
		return heldReleaseFrame{}, nil, errHeldReleaseLedger
	}
	frame := heldReleaseFrame{entry, versionOf(string(payload))}
	raw, err := json.Marshal(frame)
	if err != nil {
		return heldReleaseFrame{}, nil, errHeldReleaseLedger
	}
	return frame, append(raw, '\n'), nil
}

// consumeRoom is an upper bound on the bytes of request's consume frame: its
// sequence never exceeds heldReleaseMaxRecords and both digests have a fixed length.
func (l *heldReleaseLedger) consumeRoom(request heldContentRequest) (int, error) {
	_, raw, err := heldReleaseEncode(heldReleaseEntry{1, l.scope, heldReleaseMaxRecords, versionOf(""), "consume", request})
	if err != nil {
		return 0, errHeldReleaseLedger
	}
	return len(raw), nil
}

// append writes one frame. reserve is room that must stay free after it.
func (l *heldReleaseLedger) append(ctx context.Context, dir, f *os.File, h heldReleaseHistory, operation string, request heldContentRequest, reserve int) error {
	entry := heldReleaseEntry{1, l.scope, h.sequence + 1, h.digest, operation, request}
	frame, raw, err := heldReleaseEncode(entry)
	if err != nil {
		return errHeldReleaseLedger
	}
	limit := heldReleaseMaxBytes
	if l.maxBytes > 0 {
		limit = min(limit, l.maxBytes)
	}
	if h.size+len(raw)+reserve > limit || entry.Sequence > heldReleaseMaxRecords || ctx.Err() != nil || l.step("before-append") != nil {
		return errHeldReleaseLedger
	}
	mid := len(raw) / 2
	if n, err := f.Write(raw[:mid]); err != nil || n != mid {
		return errHeldReleaseLedger
	}
	if l.step("record-partial") != nil {
		return errHeldReleaseLedger
	}
	if n, err := f.Write(raw[mid:]); err != nil || n != len(raw)-mid {
		return errHeldReleaseLedger
	}
	if l.step("record-written") != nil || l.sync(f) != nil || l.step("file-synced") != nil ||
		l.sync(dir) != nil || l.step("directory-synced") != nil {
		return errHeldReleaseLedger
	}
	verified, err := l.load(f)
	if err != nil || verified.sequence != entry.Sequence || verified.digest != frame.Digest ||
		verified.size != h.size+len(raw) || l.certify(dir, verified) != nil || ctx.Err() != nil || l.step("verified") != nil {
		return errHeldReleaseLedger
	}
	return nil
}

func (l *heldReleaseLedger) load(f *os.File) (heldReleaseHistory, error) {
	h := heldReleaseHistory{paths: make(map[string]heldFreshnessState), ids: make(map[string]heldContentRequest)}
	if !heldReleasePrivateFile(f) {
		return h, errHeldReleaseLedger
	}
	st, err := f.Stat()
	if err != nil || st.Size() <= 0 || st.Size() > heldReleaseMaxBytes {
		return h, errHeldReleaseLedger
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return h, errHeldReleaseLedger
	}
	raw, err := io.ReadAll(io.LimitReader(f, heldReleaseMaxBytes+1))
	if err != nil || len(raw) != int(st.Size()) || raw[len(raw)-1] != '\n' {
		return h, errHeldReleaseLedger
	}
	lines := bytes.Split(raw[:len(raw)-1], []byte{'\n'})
	if len(lines) > heldReleaseMaxRecords {
		return h, errHeldReleaseLedger
	}
	for _, line := range lines {
		var frame heldReleaseFrame
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if d.Decode(&frame) != nil {
			return h, errHeldReleaseLedger
		}
		canonical, err := json.Marshal(frame)
		payload, payloadErr := json.Marshal(frame.Entry)
		e := frame.Entry
		if err != nil || payloadErr != nil || !bytes.Equal(canonical, line) || versionOf(string(payload)) != frame.Digest ||
			e.Version != 1 || e.Scope != l.scope || e.Sequence != h.sequence+1 || e.Previous != h.digest {
			return h, errHeldReleaseLedger
		}
		if h.sequence == 0 {
			if e.Operation != "init" || e.Request != (heldContentRequest{}) {
				return h, errHeldReleaseLedger
			}
		} else {
			r := e.Request
			if !l.validRequest(r) {
				return h, errHeldReleaseLedger
			}
			state := h.paths[r.Path]
			switch e.Operation {
			case "request":
				if _, exists := h.ids[r.ID]; exists || len(h.ids) >= heldReleaseMaxRequests ||
					state.Current.Revision >= r.Revision {
					return h, errHeldReleaseLedger
				}
				state.Current = r
				h.ids[r.ID] = r
			case "consume":
				if h.ids[r.ID] != r {
					return h, errHeldReleaseLedger
				}
				var result heldFreshnessResult
				state, result = reduceHeldFreshness(state, r, heldContentObservation{r.Scope, r.Path, r.DisplayedHash})
				if result != heldContentFresh {
					return h, errHeldReleaseLedger
				}
			default:
				return h, errHeldReleaseLedger
			}
			if !state.valid() {
				return h, errHeldReleaseLedger
			}
			h.paths[r.Path] = state
		}
		h.sequence, h.digest = e.Sequence, frame.Digest
		h.heads = append(h.heads, heldReleaseHead{h.sequence, h.digest, len(line) + 1 + h.size})
		h.size += len(line) + 1
	}
	return h, nil
}

// certify checks every retained witness against the complete journal, including
// witnesses beyond a truncated but otherwise valid prefix. Only the verified,
// already-synced current head can get a new witness. Failed/torn witness writes
// refuse permanently rather than overwriting an uncertain record. No witness
// contains retained text or grants any release authority.
func (l *heldReleaseLedger) certify(dir *os.File, h heldReleaseHistory) error {
	if h.sequence == 0 || len(h.heads) != int(h.sequence) {
		return errHeldReleaseLedger
	}
	scan, err := snapshotOpenAt(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return errHeldReleaseLedger
	}
	names, readErr := scan.Readdirnames(heldReleaseMaxRecords + 130)
	scan.Close()
	if readErr != nil && readErr != io.EOF || len(names) >= heldReleaseMaxRecords+130 {
		return errHeldReleaseLedger
	}
	currentPresent := false
	for _, name := range names {
		if !strings.HasPrefix(name, heldReleaseHeadPrefix) {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(name, heldReleaseHeadPrefix), 10, 64)
		if err != nil || n == 0 || n > h.sequence {
			return errHeldReleaseLedger
		}
		expected := h.heads[n-1]
		if name != expected.name() || !l.verifyHead(dir, name, expected, n == h.sequence) {
			return errHeldReleaseLedger
		}
		currentPresent = currentPresent || n == h.sequence
	}
	if currentPresent {
		return nil
	}
	head := h.heads[len(h.heads)-1]
	raw, err := json.Marshal(head)
	if err != nil {
		return errHeldReleaseLedger
	}
	f, err := snapshotOpenAt(dir, head.name(), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return errHeldReleaseLedger
	}
	defer f.Close()
	if !heldReleasePrivateFile(f) || l.step("witness-created") != nil {
		return errHeldReleaseLedger
	}
	mid := len(raw) / 2
	if n, err := f.Write(raw[:mid]); err != nil || n != mid || l.step("witness-partial") != nil {
		return errHeldReleaseLedger
	}
	if n, err := f.Write(raw[mid:]); err != nil || n != len(raw)-mid || l.step("witness-written") != nil {
		return errHeldReleaseLedger
	}
	if l.sync(f) != nil || l.step("witness-synced") != nil || l.sync(dir) != nil || l.step("witness-directory-synced") != nil ||
		!l.verifyHead(dir, head.name(), head, false) {
		return errHeldReleaseLedger
	}
	return nil
}

func (l *heldReleaseLedger) verifyHead(dir *os.File, name string, expected heldReleaseHead, syncHead bool) bool {
	f, err := snapshotOpenAt(dir, name, unix.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if !heldReleasePrivateFile(f) {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil || len(raw) > 512 {
		return false
	}
	canonical, err := json.Marshal(expected)
	return err == nil && bytes.Equal(raw, canonical) && (!syncHead || l.sync(f) == nil)
}
