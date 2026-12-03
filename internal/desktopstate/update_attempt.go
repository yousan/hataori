package desktopstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/nativehttp"
)

const (
	UpdatePrepared      = "prepared"
	UpdateSwitchStarted = "switch-started"
	UpdateReconciled    = "reconciled"
	UpdateFailed        = "failed"
	updateAttemptLimit  = 16384
)

var ErrUpdateAttemptUncertain = errors.New("desktop: update-attempt history is uncertain; evidence retained")

// UpdateAttemptBinding contains exact caller-established identities, not paths,
// version prefixes or a verdict about either manifest's trust or compatibility.
type UpdateAttemptBinding struct {
	AttemptID         string `json:"attempt_id"`
	InstanceID        string `json:"instance_id"`
	CurrentManifest   string `json:"current_manifest"`
	CandidateManifest string `json:"candidate_manifest"`
}

// UpdateAttemptReceipt records evidence only. Prepared does not mean installed
// or safe to roll back. Even Reconciled is a caller's reconciliation receipt,
// not this journal's independent claim about selection, intent or running code.
type UpdateAttemptReceipt struct {
	Binding  UpdateAttemptBinding `json:"binding"`
	Revision int                  `json:"revision"`
	Stage    string               `json:"stage"`
	Evidence string               `json:"evidence"`
	Previous string               `json:"previous"`
}

// UpdateAttemptCheckpoint is supplied by an independent durable caller store.
// Pending must survive even if all unacknowledged journal entries are lost.
// The store also durably retains the exact reserved next receipt. Acknowledging
// a successful result must CAS that same reservation to that exact receipt;
// an old successful replay must never clear another transition's Pending.
// Recovery observations cannot clear it.
type UpdateAttemptCheckpoint struct {
	Confirmed UpdateAttemptReceipt
	Pending   bool
}

// ReserveUpdateAttempt must durably compare-and-set the caller checkpoint from
// the exact confirmed predecessor, with no pending operation, to Pending before
// returning nil, retaining the exact next receipt with that reservation.
// For creation the predecessor is zero. It must refuse an
// existing reservation, including interrupted initialization. Failure must not
// authorize retry; the caller store resolves its own uncertain persistence.
// This module never implements or bypasses that store's durability contract.
// The callback must not reenter this handle; Advance holds its mutex.
type ReserveUpdateAttempt func(previous, next UpdateAttemptReceipt) error

// UpdateAttempt owns only an explicitly supplied private, disposable directory.
// All writes are exclusive new files. It never removes files, enumerates other
// attempts or opens an instance, executable, launcher or database.
type UpdateAttempt struct {
	mu        sync.Mutex
	root      *os.Root
	lease     *os.File
	binding   UpdateAttemptBinding
	history   []UpdateAttemptReceipt
	uncertain bool
	fault     func(string) error // per-handle persistence fault injection
	fileSync  func(*os.File) error
	reserve   ReserveUpdateAttempt
}

func validUpdateBinding(b UpdateAttemptBinding) bool {
	for _, s := range []string{b.AttemptID, b.InstanceID, b.CurrentManifest, b.CandidateManifest} {
		if s == "" || len(s) > 2048 || !utf8.ValidString(s) {
			return false
		}
	}
	return true
}

func updateAttemptJSON(v any) []byte {
	data, _ := json.Marshal(v) // only the bounded structs above
	return append(data, '\n')
}

func updateAttemptDigest(r UpdateAttemptReceipt) string {
	sum := sha256.Sum256(updateAttemptJSON(r))
	return hex.EncodeToString(sum[:])
}

// CreateUpdateAttempt requires an explicitly supplied, existing empty private
// directory whose parent entry the caller has already durably provisioned.
// Interrupted creation is retained and cannot be reset here. The independent
// pending reservation also survives loss of all new directory entries.
func CreateUpdateAttempt(path string, binding UpdateAttemptBinding, evidence string, reserve ReserveUpdateAttempt) (*UpdateAttempt, error) {
	return createUpdateAttempt(path, binding, evidence, reserve, nil)
}

func createUpdateAttempt(path string, binding UpdateAttemptBinding, evidence string, reserve ReserveUpdateAttempt, fault func(string) error) (_ *UpdateAttempt, err error) {
	if path == "" || reserve == nil || !validUpdateBinding(binding) || evidence == "" || len(evidence) > 4096 || !utf8.ValidString(evidence) {
		return nil, errors.New("desktop: invalid update-attempt identity or evidence")
	}
	first := UpdateAttemptReceipt{Binding: binding, Revision: 1, Stage: UpdatePrepared, Evidence: evidence}
	if len(updateAttemptJSON(first)) > updateAttemptLimit {
		return nil, errors.New("desktop: oversized update-attempt receipt")
	}
	root, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return nil, err
	}
	a := &UpdateAttempt{root: root, binding: binding, fault: fault, fileSync: (*os.File).Sync, reserve: reserve}
	defer func() {
		if err != nil {
			a.Close()
		}
	}()
	entries, err := a.inventory()
	if err != nil || len(entries) != 0 {
		return nil, ErrUpdateAttemptUncertain
	}
	if err = reserve(UpdateAttemptReceipt{}, first); err != nil {
		return nil, fmt.Errorf("%w: reservation failed", ErrUpdateAttemptUncertain)
	}
	if err = a.lock(true); err != nil {
		return nil, err
	}
	if err = a.writeExclusive("binding.json", updateAttemptJSON(binding)); err != nil {
		return nil, err
	}
	if err = a.persist(first); err != nil {
		return nil, err
	}
	a.history = []UpdateAttemptReceipt{first}
	return a, nil
}

// OpenUpdateAttempt requires the last receipt independently retained by the
// caller after a successful durable call, with no pending operation. Never
// manufacture this checkpoint from InspectUpdateAttempt. Persisting and
// authorizing that caller checkpoint belongs to future integration.
func OpenUpdateAttempt(path string, binding UpdateAttemptBinding, checkpoint UpdateAttemptCheckpoint, reserve ReserveUpdateAttempt) (_ *UpdateAttempt, err error) {
	if checkpoint.Pending || reserve == nil {
		return nil, ErrUpdateAttemptUncertain
	}
	a, err := openUpdateAttempt(path, binding)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			a.Close()
		}
	}()
	a.history, err = a.readHistory()
	if err != nil || len(a.history) == 0 || a.history[len(a.history)-1] != checkpoint.Confirmed {
		return nil, ErrUpdateAttemptUncertain
	}
	a.reserve = reserve
	return a, nil
}

// InspectUpdateAttempt returns a validated prefix when safely inspectable, even
// when recovery is uncertain. A missing/mismatched independent checkpoint or
// pending operation reports uncertainty, including a well-formed unacknowledged
// tail. It is read-only.
func InspectUpdateAttempt(path string, binding UpdateAttemptBinding, checkpoint UpdateAttemptCheckpoint) ([]UpdateAttemptReceipt, error) {
	a, err := openUpdateAttempt(path, binding)
	if err != nil {
		return nil, errors.Join(ErrUpdateAttemptUncertain, err)
	}
	defer a.Close()
	history, err := a.readHistory()
	if err != nil || checkpoint.Pending || len(history) == 0 || history[len(history)-1] != checkpoint.Confirmed {
		return history, ErrUpdateAttemptUncertain
	}
	return history, nil
}

func openUpdateAttempt(path string, binding UpdateAttemptBinding) (*UpdateAttempt, error) {
	if path == "" || !validUpdateBinding(binding) {
		return nil, ErrUpdateAttemptUncertain
	}
	root, err := nativehttp.OpenPrivateRoot(path)
	if err != nil {
		return nil, err
	}
	a := &UpdateAttempt{root: root, binding: binding, fileSync: (*os.File).Sync}
	if err := a.lock(false); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *UpdateAttempt) lock(create bool) error {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	file, err := nativehttp.OpenPrivateFile(a.root, "attempt.lock", flags)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return err
	}
	a.lease = file
	return nil
}

// Latest returns only the handle's last acknowledged receipt.
func (a *UpdateAttempt) Latest() UpdateAttemptReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.history) == 0 {
		return UpdateAttemptReceipt{}
	}
	return a.history[len(a.history)-1]
}

// Advance appends one monotonic evidence receipt. An exact repeated transition
// is idempotent, even after later receipts; a conflicting or stale predecessor
// refuses. Any persistence error poisons this handle without clearing files.
func (a *UpdateAttempt) Advance(previous UpdateAttemptReceipt, stage, evidence string) (UpdateAttemptReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.root == nil || a.uncertain {
		return UpdateAttemptReceipt{}, ErrUpdateAttemptUncertain
	}
	history, err := a.readHistory()
	if err != nil || len(history) != len(a.history) || history[len(history)-1] != a.history[len(a.history)-1] {
		a.uncertain = true
		return UpdateAttemptReceipt{}, ErrUpdateAttemptUncertain
	}
	if previous.Binding != a.binding || previous.Revision < 1 || previous.Revision > len(history) || history[previous.Revision-1] != previous ||
		evidence == "" || len(evidence) > 4096 || !utf8.ValidString(evidence) {
		return UpdateAttemptReceipt{}, errors.New("desktop: conflicting update-attempt receipt")
	}
	next := UpdateAttemptReceipt{Binding: a.binding, Revision: previous.Revision + 1, Stage: stage, Evidence: evidence, Previous: updateAttemptDigest(previous)}
	if len(updateAttemptJSON(next)) > updateAttemptLimit {
		return UpdateAttemptReceipt{}, errors.New("desktop: oversized update-attempt receipt")
	}
	if previous.Revision < len(history) {
		if history[previous.Revision] == next {
			return next, nil
		}
		return UpdateAttemptReceipt{}, errors.New("desktop: stale update-attempt revision")
	}
	if !validUpdateTransition(previous.Stage, stage) || next.Revision > 3 {
		return UpdateAttemptReceipt{}, errors.New("desktop: invalid update-attempt transition")
	}
	if a.reserve == nil || a.reserve(previous, next) != nil {
		a.uncertain = true
		return UpdateAttemptReceipt{}, ErrUpdateAttemptUncertain
	}
	if err := a.persist(next); err != nil {
		a.uncertain = true
		return UpdateAttemptReceipt{}, fmt.Errorf("%w: %v", ErrUpdateAttemptUncertain, err)
	}
	a.history = append(a.history, next)
	return next, nil
}

func validUpdateTransition(from, to string) bool {
	return from == UpdatePrepared && (to == UpdateSwitchStarted || to == UpdateFailed) ||
		from == UpdateSwitchStarted && (to == UpdateReconciled || to == UpdateFailed)
}

func (a *UpdateAttempt) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	if a.lease != nil {
		err = a.lease.Close()
		a.lease = nil
	}
	if a.root != nil {
		err = errors.Join(err, a.root.Close())
		a.root = nil
	}
	return err
}

// The inventory is bounded to eight known files for one attempt, not an
// enumeration of releases or attempts. Unknown entries are retained/refused.
func (a *UpdateAttempt) inventory() (map[string]bool, error) {
	dir, err := a.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(9)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > 8 {
		return nil, ErrUpdateAttemptUncertain
	}
	names := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		allowed := name == "attempt.lock" || name == "binding.json"
		for i := 1; i <= 3; i++ {
			allowed = allowed || name == fmt.Sprintf("receipt-%d.json", i) || name == fmt.Sprintf("receipt-%d.seal", i)
		}
		if !allowed {
			return nil, ErrUpdateAttemptUncertain
		}
		names[name] = true
	}
	return names, nil
}

func (a *UpdateAttempt) read(name string) ([]byte, error) {
	file, err := nativehttp.OpenPrivateFile(a.root, name, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, updateAttemptLimit+1))
	if err != nil || len(data) > updateAttemptLimit {
		return nil, ErrUpdateAttemptUncertain
	}
	return data, nil
}

func (a *UpdateAttempt) readHistory() ([]UpdateAttemptReceipt, error) {
	names, err := a.inventory()
	if err != nil {
		return nil, ErrUpdateAttemptUncertain
	}
	locked, err := a.lease.Stat()
	current, statErr := a.root.Lstat("attempt.lock")
	if err != nil || statErr != nil || !os.SameFile(locked, current) {
		return nil, ErrUpdateAttemptUncertain
	}
	data, err := a.read("binding.json")
	if err != nil || !bytes.Equal(data, updateAttemptJSON(a.binding)) {
		return nil, ErrUpdateAttemptUncertain
	}
	var history []UpdateAttemptReceipt
	gap := false
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("receipt-%d", i)
		if !names[name+".json"] && !names[name+".seal"] {
			gap = true
			continue
		}
		data, err := a.read(name + ".json")
		var receipt UpdateAttemptReceipt
		if gap || err != nil || json.Unmarshal(data, &receipt) != nil || !bytes.Equal(data, updateAttemptJSON(receipt)) ||
			receipt.Binding != a.binding || receipt.Revision != i || receipt.Evidence == "" || len(receipt.Evidence) > 4096 || !utf8.ValidString(receipt.Evidence) {
			return history, ErrUpdateAttemptUncertain
		}
		if i == 1 {
			if receipt.Stage != UpdatePrepared || receipt.Previous != "" {
				return history, ErrUpdateAttemptUncertain
			}
		} else if !validUpdateTransition(history[i-2].Stage, receipt.Stage) || receipt.Previous != updateAttemptDigest(history[i-2]) {
			return history, ErrUpdateAttemptUncertain
		}
		seal, err := a.read(name + ".seal")
		if err != nil || string(seal) != updateAttemptDigest(receipt)+"\n" {
			return history, ErrUpdateAttemptUncertain
		}
		history = append(history, receipt)
	}
	if len(history) == 0 {
		return history, ErrUpdateAttemptUncertain
	}
	return history, nil
}

func (a *UpdateAttempt) persist(receipt UpdateAttemptReceipt) error {
	name := fmt.Sprintf("receipt-%d", receipt.Revision)
	if err := a.writeExclusive(name+".json", updateAttemptJSON(receipt)); err != nil {
		return err
	}
	return a.writeExclusive(name+".seal", []byte(updateAttemptDigest(receipt)+"\n"))
}

func (a *UpdateAttempt) writeExclusive(name string, data []byte) error {
	step := func(point string) error {
		if a.fault != nil {
			return a.fault(name + ":" + point)
		}
		return nil
	}
	if err := step("create"); err != nil {
		return err
	}
	file, err := nativehttp.OpenPrivateFile(a.root, name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	err = step("write")
	if err == nil {
		var n int
		n, err = file.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = step("file-sync")
	}
	if err == nil {
		err = a.fileSync(file)
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	if err := step("dir-sync"); err != nil {
		return err
	}
	dir, err := a.root.Open(".")
	if err != nil {
		return err
	}
	err = a.fileSync(dir)
	return errors.Join(err, dir.Close())
}
