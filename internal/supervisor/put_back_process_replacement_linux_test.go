package supervisor

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// These tests pause a fixture restore at a boundary before its exchange and
// let a separate, test-owned process atomically replace the live pathname, as
// an editor saving through a temporary file would. The restorer then resumes
// and the private state is reopened, as after a daemon restart. No outcome
// may certify a clean restore of the stale preparation, and the original, the
// displaced and the newly competing work must all stay recoverable.

const (
	replacementRole = "supervisor-put-back-process-replacement"
	// The helper reads the target from here and appends its record to the
	// file named by replacementRecordEnv, besides answering on stdout.
	replacementTargetEnv = "HATAORI_PUT_BACK_REPLACEMENT_TARGET"
	replacementRecordEnv = "HATAORI_PUT_BACK_REPLACEMENT_RECORD"
)

const (
	replacementCleanRestore     = "clean-restore-reported"
	replacementWrongOutcome     = "outcome-not-in-contract"
	replacementOriginalLost     = "original-lost"
	replacementDisplacedLost    = "displaced-lost"
	replacementCompetingLost    = "competing-work-lost"
	replacementSentinelChanged  = "unrelated-source-changed"
	replacementInventoryChanged = "inventory-classification-changed"
	replacementRetryAllowed     = "retry-not-refused"
	replacementHistoryChanged   = "attempt-history-changed"
	replacementEvidenceChanged  = "recovery-evidence-changed"
	replacementSourceChanged    = "source-changed-by-recovery"
)

var (
	replacementOriginal  = []byte("original\x00\xff\r\n")
	replacementDisplaced = []byte("displaced\x00\xfe\r\n")
)

func init() {
	crashHelpers[replacementRole] = runReplacementHelper
}

// replacementRecord is what the helper process itself observed after its
// rename: the bytes it wrote and the inode that now carries them.
type replacementRecord struct {
	PID     int
	Content []byte
	Dev     uint64
	Ino     uint64
}

// runReplacementHelper waits for one "replace" line on stdin, atomically
// replaces the target through a temporary file in the same directory, and
// reports what it wrote. It then holds until stdin closes.
func runReplacementHelper() {
	target := os.Getenv(replacementTargetEnv)
	recordPath := os.Getenv(replacementRecordEnv)
	if target == "" || recordPath == "" {
		crashHelperFatal("missing replacement target or record path")
	}
	in := bufio.NewReader(os.Stdin)
	line, err := in.ReadString('\n')
	if err != nil || line != "replace\n" {
		crashHelperFatalf("no replace request: %q, %v", line, err)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		crashHelperFatal(err)
	}
	// The bytes are chosen here, not by the test, so the test can only find
	// them through this process's own record.
	content := []byte("COMPETING_PROCESS_WORK_2839:" + hex.EncodeToString(random[:]) + "\x00\xfa\r\n")
	dir := filepath.Dir(target)
	temp := filepath.Join(dir, ".replacement-"+hex.EncodeToString(random[:8]))
	f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		crashHelperFatal(err)
	}
	if _, err := f.Write(content); err != nil {
		crashHelperFatal(err)
	}
	if err := f.Sync(); err != nil {
		crashHelperFatal(err)
	}
	if err := f.Close(); err != nil {
		crashHelperFatal(err)
	}
	if err := os.Rename(temp, target); err != nil {
		crashHelperFatal(err)
	}
	d, err := os.Open(dir)
	if err != nil {
		crashHelperFatal(err)
	}
	if err := d.Sync(); err != nil {
		crashHelperFatal(err)
	}
	d.Close()
	placed, err := os.Open(target)
	if err != nil {
		crashHelperFatal(err)
	}
	st, err := placed.Stat()
	if err != nil {
		crashHelperFatal(err)
	}
	readBack, err := io.ReadAll(placed)
	placed.Close()
	if err != nil || !bytes.Equal(readBack, content) {
		crashHelperFatalf("replacement not observed at the target: %v", err)
	}
	sys := st.Sys().(*syscall.Stat_t)
	raw, err := json.Marshal(replacementRecord{os.Getpid(), content, uint64(sys.Dev), uint64(sys.Ino)})
	if err != nil {
		crashHelperFatal(err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(recordPath, raw, 0o600); err != nil {
		crashHelperFatal(err)
	}
	if _, err := os.Stdout.Write(raw); err != nil {
		crashHelperFatal(err)
	}
	// Hold until the test closes stdin; the test then expects exit 0.
	if _, err := io.Copy(io.Discard, in); err != nil {
		crashHelperFatal(err)
	}
	os.Exit(0)
}

// replacementHelper is one test-owned helper process and its pipes.
type replacementHelper struct {
	child  *crashLifetimeChild
	stdin  io.WriteCloser
	lines  chan string
	record string
	stderr *bytes.Buffer
}

func startReplacementHelper(t *testing.T, target string) *replacementHelper {
	t.Helper()
	h := &replacementHelper{lines: make(chan string, 1), record: filepath.Join(t.TempDir(), "replacement.json"), stderr: &bytes.Buffer{}}
	cmd := crashHelperCommand(replacementRole)
	cmd.Env = append(cmd.Env, replacementTargetEnv+"="+target, replacementRecordEnv+"="+h.record)
	cmd.Stderr = h.stderr
	var err error
	if h.stdin, err = cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	// startCrashLifetimeProcess registers a cleanup that kills this direct
	// child only, and only while it still runs; nothing else is signalled.
	h.child = startCrashLifetimeProcess(t, cmd)
	t.Cleanup(func() { h.stdin.Close() })
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		h.lines <- line
	}()
	return h
}

// replace asks the helper to replace the target and blocks until it reports
// the completed rename. The deadline only guards against a hung helper; the
// ordering comes from the pipe handshake.
func (h *replacementHelper) replace(t *testing.T) replacementRecord {
	t.Helper()
	if _, err := io.WriteString(h.stdin, "replace\n"); err != nil {
		t.Fatalf("replacement helper not listening: %v", err)
	}
	var line string
	select {
	case line = <-h.lines:
	case <-time.After(30 * time.Second):
		t.Fatalf("replacement helper did not answer: %s", h.stderr)
	}
	var fromPipe, fromFile replacementRecord
	if err := json.Unmarshal([]byte(line), &fromPipe); err != nil {
		t.Fatalf("replacement helper answer %q: %v (%s)", line, err, h.stderr)
	}
	raw, err := os.ReadFile(h.record)
	if err != nil || json.Unmarshal(raw, &fromFile) != nil || !reflect.DeepEqual(fromPipe, fromFile) {
		t.Fatalf("replacement record file disagrees with the pipe: %v", err)
	}
	if fromPipe.PID != h.child.identity.PID || len(fromPipe.Content) == 0 || fromPipe.Ino == 0 {
		t.Fatalf("replacement not done by the owned helper: %+v", fromPipe)
	}
	return fromPipe
}

// finish closes the helper's stdin and requires its ordinary exit.
func (h *replacementHelper) finish(t *testing.T) {
	t.Helper()
	h.stdin.Close()
	if err := h.child.wait(t); err != nil {
		t.Fatalf("replacement helper failed: %v (%s)", err, h.stderr)
	}
}

// replacementRig is a fixture after one restore during which another process
// replaced the live pathname. Every handle the restore used is reopened.
type replacementRig struct {
	putBackFixture
	boundary  string
	ref       putBackRef
	result    putBackRestoreResult
	err       error
	displaced os.FileInfo            // the live inode the restore pinned
	record    replacementRecord      // what the helper wrote
	baseline  putBackInventoryResult // the production scan before the restore
	source    map[string][]byte      // source bytes before the restore
	after     map[string][]byte      // source bytes right after the restore
	evidence  map[string][]byte      // private state right after the restore
}

// replacementExchange is the rename the restorer issues at its final-name
// boundary. Production uses unix.Renameat2; negative controls substitute one
// that drops a protection.
type replacementExchange func(oldfd int, old string, newfd int, name string, flags uint) error

// newReplacementRig pauses the restore at boundary: "before-mutation" (the
// existing hook before the mutation-boundary checks) or "exchange" (the
// rename call itself, after every check passed).
func newReplacementRig(t *testing.T, boundary string, exchange replacementExchange) *replacementRig {
	t.Helper()
	f := newPutBackRestoreFixture(t, replacementOriginal, false, replacementDisplaced, false)
	f.put(t, "unrelated/sentinel", []byte("UNRELATED_SENTINEL_2839\x00\xf9"))
	ref := f.prepare(t)
	g := &replacementRig{putBackFixture: f, boundary: boundary, ref: ref}
	g.baseline = productionInventoryScan(&putBackInventory{snapshots: f.snapshots})
	if g.baseline.Status != putBackInventoryComplete || len(g.baseline.Entries) != 1 || g.baseline.Entries[0].Preparation != ref {
		t.Fatalf("fixture inventory is not the expected baseline: %#v", g.baseline)
	}
	target := filepath.Join(f.sourceDir, f.w.path)
	var err error
	if g.displaced, err = os.Stat(target); err != nil {
		t.Fatal(err)
	}
	g.source = putBackStateBytes(t, f.sourceDir)
	helper := startReplacementHelper(t, target)
	replaced := false
	pause := func() {
		if replaced {
			t.Fatal("restore paused twice")
		}
		replaced = true
		g.record = helper.replace(t)
	}
	r := putBackTestRestorer(f)
	switch boundary {
	case "before-mutation":
		r.hook = func(at string) error {
			if at == boundary {
				pause()
			}
			return nil
		}
	case "exchange":
		if exchange == nil {
			exchange = unix.Renameat2
		}
		r.renameFn = func(oldfd int, old string, newfd int, name string, flags uint) error {
			pause()
			return exchange(oldfd, old, newfd, name, flags)
		}
	default:
		t.Fatalf("unknown boundary %q", boundary)
	}
	g.result, g.err = r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	helper.finish(t)
	if !replaced {
		t.Fatalf("restore never reached the %s boundary: %+v, %v", boundary, g.result, g.err)
	}
	if bytes.Equal(g.record.Content, replacementOriginal) || bytes.Equal(g.record.Content, replacementDisplaced) {
		t.Fatal("competing bytes are not distinguishable")
	}
	g.after = putBackStateBytes(t, f.sourceDir)
	g.evidence = putBackStateBytes(t, f.stateDir)
	g.reopen(t)
	return g
}

// reopen drops the restore's snapshot, preparation and source handles and
// opens them again, as after a daemon restart.
func (g *replacementRig) reopen(t *testing.T) {
	t.Helper()
	g.putBackFixture.source.Close()
	g.snapshots.state.Close()
	state, err := os.OpenRoot(g.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(g.sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		state.Close()
		source.Close()
	})
	g.snapshots = &fileSnapshots{state: state}
	g.preparations = &putBackPreparations{snapshots: g.snapshots}
	g.putBackFixture.source = source
}

// replacementObservation is what one recovery pass saw and tried.
type replacementObservation struct {
	inventory putBackInventoryResult
	retries   []putBackRestoreResult
	retryErrs []error
}

// observe scans the reopened state read-only, then runs the ordinary retries
// an operator trusting it might try: every returned preparation for the held
// path, the known preparation, and a fresh re-preparation where one is taken.
func (g *replacementRig) observe(t *testing.T) replacementObservation {
	t.Helper()
	var obs replacementObservation
	inventory := &putBackInventory{snapshots: g.snapshots}
	obs.inventory = assertInventoryReadOnly(t, g.putBackFixture, func() putBackInventoryResult { return productionInventoryScan(inventory) })
	r := putBackTestRestorer(g.putBackFixture)
	retry := func(ref putBackRef, original snapshotRef, current string) {
		got, err := r.restore(g.putBackFixture.source, ref, original, "scope", g.w, current)
		obs.retries, obs.retryErrs = append(obs.retries, got), append(obs.retryErrs, err)
	}
	for _, entry := range obs.inventory.Entries {
		if entry.Preparation.binding.Original.Path == g.w.path {
			retry(entry.Preparation, entry.Original, entry.Preparation.binding.Current)
		}
	}
	retry(g.ref, g.original, g.current)
	if again, err := g.preparations.prepare(g.putBackFixture.source, g.original, "scope", g.w, g.current); err == nil {
		retry(again, g.original, g.current)
	}
	return obs
}

// expectedOutcome is the shipped contract for each pause point. Before the
// mutation the retention link exists, so a refusal must require recovery;
// at the exchange the rename ran, so the outcome must stay uncertain.
func (g *replacementRig) expectedOutcome() bool {
	switch g.boundary {
	case "before-mutation":
		return g.result.Status == putBackRestoreRecoveryRequired && g.result.RetentionLinked && !g.result.Mutated && g.result.Attempt != ""
	case "exchange":
		return g.result.Status == putBackRestoreUncertain && g.result.Mutated && g.result.Attempt != ""
	}
	return false
}

// replacementFind reports whether a file somewhere under the source or the
// private state is the given inode and holds exactly want.
func replacementFind(t *testing.T, dirs []string, dev, ino uint64, want []byte) bool {
	t.Helper()
	found := false
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || found {
				return err
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			sys, ok := info.Sys().(*syscall.Stat_t)
			if !ok || uint64(sys.Dev) != dev || uint64(sys.Ino) != ino || !info.Mode().IsRegular() {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			found = bytes.Equal(raw, want)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

// violations names every way the restore or the recovery pass reported a
// clean restore of stale content or lost one of the three versions. It
// returns names rather than failing, so negative controls can show that
// each no-loss check is actually exercised.
func (g *replacementRig) violations(t *testing.T, obs replacementObservation) []string {
	t.Helper()
	var found []string
	add := func(name string) {
		if !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	if g.err == nil || g.result.Status == putBackRestoreRestored {
		add(replacementCleanRestore)
	}
	if !g.expectedOutcome() {
		add(replacementWrongOutcome)
	}
	// The original stays recoverable from its prepared snapshot.
	prepared, err := g.preparations.read(g.ref, g.original, "scope", g.w, g.current)
	if err != nil || prepared.OriginalAbsent || !bytes.Equal(prepared.Original, replacementOriginal) {
		add(replacementOriginalLost)
	}
	// The displaced inode the restore pinned stays privately retained, and
	// its prepared copy stays readable.
	if err != nil || prepared.DisplacedAbsent || !bytes.Equal(prepared.Displaced, replacementDisplaced) {
		add(replacementDisplacedLost)
	}
	attempt := filepath.Join(g.stateDir, putBackRestoreDirectory, g.result.Attempt)
	retained, err := os.Stat(filepath.Join(attempt, "retained-displaced"))
	if g.result.Attempt == "" || err != nil || !os.SameFile(retained, g.displaced) {
		add(replacementDisplacedLost)
	} else if raw, err := os.ReadFile(filepath.Join(attempt, "retained-displaced")); err != nil || !bytes.Equal(raw, replacementDisplaced) {
		add(replacementDisplacedLost)
	}
	// The competing process's inode, with exactly the bytes it recorded, is
	// still reachable in the source or the private state.
	if !replacementFind(t, []string{g.sourceDir, g.stateDir}, g.record.Dev, g.record.Ino, g.record.Content) {
		add(replacementCompetingLost)
	}
	// Every other source file is byte-identical to before the restore.
	target := filepath.Join(g.sourceDir, g.w.path)
	now := putBackStateBytes(t, g.sourceDir)
	for path, raw := range g.source {
		if path != target && !bytes.Equal(raw, now[path]) {
			add(replacementSentinelChanged)
		}
	}
	for path := range now {
		if _, ok := g.source[path]; !ok {
			add(replacementSentinelChanged)
		}
	}
	if !reflect.DeepEqual(g.after, now) {
		add(replacementSourceChanged)
	}
	if !reflect.DeepEqual(obs.inventory, g.baseline) {
		add(replacementInventoryChanged)
	}
	if len(obs.retries) == 0 {
		add(replacementRetryAllowed)
	}
	for i, retry := range obs.retries {
		if obs.retryErrs[i] == nil || retry.Status == putBackRestoreRestored || retry.Mutated || retry.RetentionLinked || retry.Attempt != "" {
			add(replacementRetryAllowed)
		}
	}
	history, err := os.ReadDir(filepath.Join(g.stateDir, putBackRestoreDirectory))
	if err != nil || len(history) != 1 || history[0].Name() != g.result.Attempt {
		add(replacementHistoryChanged)
	}
	if !reflect.DeepEqual(g.evidence, putBackStateBytes(t, g.stateDir)) {
		add(replacementEvidenceChanged)
	}
	return found
}

func TestPutBackRestoreCrossProcessReplacementKeepsAllWork(t *testing.T) {
	for _, boundary := range []string{"before-mutation", "exchange"} {
		t.Run(boundary, func(t *testing.T) {
			g := newReplacementRig(t, boundary, nil)
			first := g.observe(t)
			if len(first.retries) == 0 {
				t.Fatalf("ordinary retry not exercised: %+v", first)
			}
			if v := g.violations(t, first); len(v) != 0 {
				t.Fatalf("cross-process replacement certified or lost work: %v (%+v, %v; %#v)", v, g.result, g.err, first)
			}
			// The newly competing work is where the contract puts it: still
			// public when the restore refused, privately exchanged otherwise.
			where := filepath.Join(g.sourceDir, g.w.path)
			if boundary == "exchange" {
				where = filepath.Join(g.stateDir, putBackRestoreDirectory, g.result.Attempt, "original")
			}
			if raw, err := os.ReadFile(where); err != nil || !bytes.Equal(raw, g.record.Content) {
				t.Fatalf("competing work not at %s", strings.TrimPrefix(where, filepath.Dir(g.stateDir)))
			}
			// A repeated recovery pass sees the same evidence and changes nothing.
			second := g.observe(t)
			if v := g.violations(t, second); len(v) != 0 || !reflect.DeepEqual(second.inventory, first.inventory) {
				t.Fatalf("repeated recovery changed the outcome: %v (%#v)", v, second)
			}
		})
	}
}

// The controls are compiling restorers that each drop one protection at the
// final name while the same helper replaces it. The checks that pass above
// must name the lost work.
func TestPutBackRestoreCrossProcessReplacementNegativeControls(t *testing.T) {
	controls := map[string]replacementExchange{
		// Without unknown-inode retention: an overwriting rename instead of
		// an exchange drops whatever is at the final name.
		"unknown-inode-retention-removed": func(oldfd int, old string, newfd int, name string, _ uint) error {
			return unix.Renameat2(oldfd, old, newfd, name, 0)
		},
		// Without final-name identity: the restorer trusts that the final
		// name is still the inode it pinned and privately retained, so it
		// removes the name and places the original without replacing.
		"final-name-identity-removed": func(oldfd int, old string, newfd int, name string, _ uint) error {
			if err := unix.Unlinkat(newfd, name, 0); err != nil {
				return err
			}
			return unix.Renameat2(oldfd, old, newfd, name, unix.RENAME_NOREPLACE)
		},
	}
	for name, exchange := range controls {
		t.Run(name, func(t *testing.T) {
			g := newReplacementRig(t, "exchange", exchange)
			v := g.violations(t, g.observe(t))
			if !slices.Contains(v, replacementCompetingLost) {
				t.Fatalf("%s not caught as %s: %v (%+v, %v)", name, replacementCompetingLost, v, g.result, g.err)
			}
		})
	}
	t.Run("checks-pass-without-control", func(t *testing.T) {
		g := newReplacementRig(t, "exchange", unix.Renameat2)
		if v := g.violations(t, g.observe(t)); len(v) != 0 {
			t.Fatalf("control setup alone fails the checks: %v", v)
		}
	})
}

// A helper that never sees a replace request must exit on its own when the
// test closes its stdin, without any signal.
func TestPutBackReplacementHelperEndsOnClosedInput(t *testing.T) {
	f := newPutBackRestoreFixture(t, replacementOriginal, false, replacementDisplaced, false)
	before := putBackStateBytes(t, f.sourceDir)
	h := startReplacementHelper(t, filepath.Join(f.sourceDir, f.w.path))
	h.stdin.Close()
	err := h.child.wait(t)
	var exit *osexec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("helper without a request did not refuse: %v", err)
	}
	if !reflect.DeepEqual(before, putBackStateBytes(t, f.sourceDir)) {
		t.Fatal("helper changed the source without a request")
	}
}
