package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"
)

// These tests kill a real restore process while it puts back an original
// absence, then reopen the private state and the source and run the production
// inventory. Restoring an absence removes the live name, so every boundary must
// leave the displaced current bytes privately recoverable whenever the live
// name is gone, and the inventory must neither stand in for reconciliation nor
// change any evidence.

const (
	absenceCrashLiveUnknown       = "live-neither-current-nor-absent"
	absenceCrashDisplacedLost     = "displaced-retention-lost"
	absenceCrashAttemptChanged    = "attempt-evidence-changed"
	absenceCrashPreparationLost   = "preparation-unrecoverable"
	absenceCrashAbsenceLost       = "original-absence-binding-lost"
	absenceCrashEmptyInventory    = "empty-complete-inventory"
	absenceCrashMissingIdentity   = "missing-preparation-identity"
	absenceCrashUnknownInventory  = "unknown-inventory-status"
	absenceCrashRetryAllowed      = "retry-not-refused"
	absenceCrashEvidenceChanged   = "recovery-evidence-changed"
	absenceCrashSentinelChanged   = "unrelated-sentinel-changed"
	absenceCrashHelperExit        = 73
	absenceCrashHelperTimeLimit   = time.Minute
	absenceCrashUnrelatedSentinel = "UNTRACKED_SENTINEL\x00\xff"
)

// The boundaries around the namespace change: before it, right after the
// rename removed the live name, and after the rename was made durable.
var absenceCrashBoundaries = []string{"before-mutation", "mutated", "namespace-synced"}

var absenceCrashCurrent = []byte("current\x00\xfe\r\n")

// absenceCrashRig is a disposable source/state pair after a real restore
// process exited at a boundary while putting back an original absence.
type absenceCrashRig struct {
	putBackFixture
	ref      putBackRef
	boundary string
	attempt  string            // the only restore attempt the crashed process left
	evidence map[string][]byte // private state right after the crash
}

func newAbsenceCrashRig(t *testing.T, boundary string) absenceCrashRig {
	t.Helper()
	f := newPutBackRestoreFixture(t, nil, true, absenceCrashCurrent, false)
	ref := f.prepare(t)
	if f.original.binding.Version != "" || ref.binding.Original.Version != "" {
		t.Fatal("fixture did not prepare an original absence")
	}
	runAbsenceCrashHelper(t, f, boundary)
	history, err := os.ReadDir(filepath.Join(f.stateDir, putBackRestoreDirectory))
	if err != nil || len(history) != 1 {
		t.Fatalf("crash at %s did not leave exactly one restore attempt: %v, %v", boundary, history, err)
	}
	g := absenceCrashRig{f, ref, boundary, history[0].Name(), putBackStateBytes(t, f.stateDir)}
	g.reopen(t)
	return g
}

// runAbsenceCrashHelper runs the existing restore crash helper and requires
// its injected exit: a timeout, a skip or an ordinary failure is not a crash.
func runAbsenceCrashHelper(t *testing.T, f putBackFixture, boundary string) {
	t.Helper()
	cmd := crashHelperCommand(restoreCrashRole)
	cmd.Env = append(cmd.Env, "HATAORI_RESTORE_TEST_CRASH="+boundary, "HATAORI_RESTORE_TEST_SOURCE="+f.sourceDir, "HATAORI_RESTORE_TEST_STATE="+f.stateDir)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(absenceCrashHelperTimeLimit):
		// Wait has not returned, so this direct child is not reaped yet.
		cmd.Process.Kill()
		<-done
		t.Fatalf("crash helper timed out before boundary %s: %s", boundary, output.String())
	}
	var exit *osexec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != absenceCrashHelperExit {
		t.Fatalf("crash boundary %s not reached: %v: %s", boundary, err, output.String())
	}
}

// reopen drops every handle the test opened before the crash and opens the
// private state and the source again, as after a daemon restart.
func (g *absenceCrashRig) reopen(t *testing.T) {
	t.Helper()
	g.source.Close()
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
	g.source = source
}

func (g absenceCrashRig) attemptPath(name string) string {
	return filepath.Join(g.stateDir, putBackRestoreDirectory, g.attempt, name)
}

// absenceCrashObservation is what a recovery view saw of the rig.
type absenceCrashObservation struct {
	inventory  putBackInventoryResult
	reprepared bool
	retries    []putBackRestoreResult
	retryErrs  []error
}

// observe scans the reopened state and then tries ordinary restores with what
// the scan returned and with a fresh re-preparation, as an operator tool that
// trusted the scan might. act, when set, runs between the scan and the retries.
func (g absenceCrashRig) observe(t *testing.T, scan func(*putBackInventory) putBackInventoryResult, act func()) absenceCrashObservation {
	t.Helper()
	var obs absenceCrashObservation
	inventory := &putBackInventory{snapshots: g.snapshots}
	obs.inventory = assertInventoryReadOnly(t, g.putBackFixture, func() putBackInventoryResult { return scan(inventory) })
	if act != nil {
		act()
	}
	r := putBackTestRestorer(g.putBackFixture)
	retry := func(ref putBackRef, original snapshotRef) {
		got, err := r.restore(g.source, ref, original, "scope", g.w, g.current)
		obs.retries, obs.retryErrs = append(obs.retries, got), append(obs.retryErrs, err)
	}
	for _, entry := range obs.inventory.Entries {
		retry(entry.Preparation, entry.Original)
	}
	// Once the live name is gone, the current version cannot be prepared
	// again; before the mutation it can, and its restore must still refuse.
	if again, err := g.preparations.prepare(g.source, g.original, "scope", g.w, g.current); err == nil {
		obs.reprepared = true
		retry(again, g.original)
	}
	return obs
}

// violations names every way the rig or the observation hides or discards
// what the crashed attempt left. It returns names rather than failing, so the
// negative controls can show that each protection is actually checked.
func (g absenceCrashRig) violations(t *testing.T, obs absenceCrashObservation) []string {
	t.Helper()
	var found []string
	add := func(name string) {
		if !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	livePath := filepath.Join(g.sourceDir, g.w.path)
	live, liveErr := os.Lstat(livePath)
	liveAbsent := errors.Is(liveErr, os.ErrNotExist)
	if !liveAbsent {
		// An empty file at the live name is not the restored absence.
		raw, err := os.ReadFile(livePath)
		if liveErr != nil || !live.Mode().IsRegular() || err != nil || !bytes.Equal(raw, absenceCrashCurrent) {
			add(absenceCrashLiveUnknown)
		}
	}
	if liveAbsent {
		// The rename moved the live inode into the attempt, where it stays
		// linked as both the moved and the retained displaced version.
		if !g.displacedRetained("displaced", "retained-displaced") {
			add(absenceCrashDisplacedLost)
		}
	} else if liveErr == nil && !g.displacedRetainedLive(live) {
		add(absenceCrashDisplacedLost)
	}
	g.attemptViolations(add)
	got, err := g.preparations.read(g.ref, g.original, "scope", g.w, g.current)
	if err != nil {
		add(absenceCrashPreparationLost)
		add(absenceCrashAbsenceLost)
	} else {
		if got.DisplacedAbsent || !bytes.Equal(got.Displaced, absenceCrashCurrent) {
			add(absenceCrashPreparationLost)
		}
		if !got.OriginalAbsent || got.Original != nil {
			add(absenceCrashAbsenceLost)
		}
	}
	// Absence has no content version; the empty-file digest is a version.
	if g.original.binding.Version != "" || g.ref.binding.Original.Version != "" {
		add(absenceCrashAbsenceLost)
	}
	switch obs.inventory.Status {
	case putBackInventoryComplete:
		if len(obs.inventory.Entries) == 0 {
			add(absenceCrashEmptyInventory)
		}
		if !g.inventoryHasPreparation(obs.inventory) {
			add(absenceCrashMissingIdentity)
		}
	case putBackInventoryIncomplete, putBackInventoryRefused:
		// Explicitly not a completed recovery; entries are optional.
	default:
		add(absenceCrashUnknownInventory)
	}
	for _, entry := range obs.inventory.Entries {
		if entry.Preparation.binding.Original.Version != "" || entry.Original.binding.Version != "" {
			add(absenceCrashAbsenceLost)
		}
	}
	if len(obs.retries) == 0 {
		add(absenceCrashRetryAllowed)
	}
	for i, retry := range obs.retries {
		if obs.retryErrs[i] == nil || retry.Status == putBackRestoreRestored || retry.Mutated || retry.RetentionLinked || retry.Attempt != "" {
			add(absenceCrashRetryAllowed)
		}
	}
	if !reflect.DeepEqual(g.evidence, putBackStateBytes(t, g.stateDir)) {
		add(absenceCrashEvidenceChanged)
	}
	if raw, err := os.ReadFile(filepath.Join(g.sourceDir, "notes/untracked")); err != nil || string(raw) != absenceCrashUnrelatedSentinel {
		add(absenceCrashSentinelChanged)
	}
	return found
}

// displacedRetained reports whether every named attempt entry is the same
// private inode holding exactly the displaced current bytes, and no other
// name links it.
func (g absenceCrashRig) displacedRetained(names ...string) bool {
	var first os.FileInfo
	for _, name := range names {
		f, err := os.Open(g.attemptPath(name))
		if err != nil {
			return false
		}
		st, statErr := f.Stat()
		private := snapshotPrivate(f, false)
		raw, readErr := putBackRestoreBytes(f)
		f.Close()
		if statErr != nil || private != nil || readErr != nil || !bytes.Equal(raw, absenceCrashCurrent) ||
			uint64(st.Sys().(*syscall.Stat_t).Nlink) != uint64(len(names)) {
			return false
		}
		if first == nil {
			first = st
		} else if !os.SameFile(first, st) {
			return false
		}
	}
	return first != nil && g.attemptPrivate()
}

// displacedRetainedLive reports whether the live current inode is the one the
// attempt privately retained before any public name could be removed.
func (g absenceCrashRig) displacedRetainedLive(live os.FileInfo) bool {
	retained, err := os.Stat(g.attemptPath("retained-displaced"))
	return err == nil && os.SameFile(live, retained) && live.Sys().(*syscall.Stat_t).Nlink == 2 && g.attemptPrivate() && g.retainedBytes()
}

func (g absenceCrashRig) retainedBytes() bool {
	f, err := os.Open(g.attemptPath("retained-displaced"))
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := putBackRestoreBytes(f)
	return err == nil && snapshotPrivate(f, false) == nil && bytes.Equal(raw, absenceCrashCurrent)
}

func (g absenceCrashRig) attemptPrivate() bool {
	for _, dir := range []string{g.stateDir, filepath.Join(g.stateDir, putBackRestoreDirectory), g.attemptPath(".")} {
		f, err := os.Open(dir)
		if err != nil {
			return false
		}
		private := snapshotPrivate(f, true)
		f.Close()
		if private != nil {
			return false
		}
	}
	return true
}

// attemptViolations checks that the crashed attempt is still the only one and
// still names exactly this preparation, with the entries its boundary implies.
func (g absenceCrashRig) attemptViolations(add func(string)) {
	history, err := os.ReadDir(filepath.Join(g.stateDir, putBackRestoreDirectory))
	if err != nil || len(history) != 1 || history[0].Name() != g.attempt {
		add(absenceCrashAttemptChanged)
		return
	}
	raw, err := os.ReadFile(g.attemptPath("manifest"))
	var manifest putBackRestoreManifest
	if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest != (putBackRestoreManifest{g.ref.binding, g.ref.digest}) {
		add(absenceCrashAttemptChanged)
	}
	entries, err := os.ReadDir(g.attemptPath("."))
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	// An absent original never stages an "original" entry.
	want := []string{"manifest", "retained-displaced"}
	if g.boundary != "before-mutation" {
		want = []string{"displaced", "manifest", "retained-displaced"}
	}
	if err != nil || !slices.Equal(names, want) {
		add(absenceCrashAttemptChanged)
	}
}

func (g absenceCrashRig) inventoryHasPreparation(got putBackInventoryResult) bool {
	displaced := snapshotBinding{"scope", g.w.path, g.current}
	for _, entry := range got.Entries {
		if entry.Preparation == g.ref && entry.Original == g.original && entry.Displaced.binding == displaced && entry.Displaced.digest != "" {
			return true
		}
	}
	return false
}

func (g absenceCrashRig) liveAbsent(t *testing.T) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(g.sourceDir, g.w.path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err != nil
}

func TestPutBackAbsenceCrashInventoryKeepsEvidence(t *testing.T) {
	for _, boundary := range absenceCrashBoundaries {
		t.Run(boundary, func(t *testing.T) {
			g := newAbsenceCrashRig(t, boundary)
			// The rename is what removes the live name: the boundaries on
			// either side of it must actually be observed.
			if absent := g.liveAbsent(t); absent != (boundary != "before-mutation") {
				t.Fatalf("crash at %s left the live name absent=%t", boundary, absent)
			}
			obs := g.observe(t, productionInventoryScan, nil)
			if obs.inventory.Status != putBackInventoryComplete || len(obs.inventory.Entries) != 1 || !g.inventoryHasPreparation(obs.inventory) {
				t.Fatalf("inventory lost the crashed preparation: %#v", obs.inventory)
			}
			wantRetries := 1
			if obs.reprepared {
				wantRetries++
			}
			if obs.reprepared != (boundary == "before-mutation") || len(obs.retries) != wantRetries {
				t.Fatalf("ordinary retry and re-preparation not exercised as expected: %+v", obs)
			}
			if v := g.violations(t, obs); len(v) != 0 {
				t.Fatalf("crash at %s hid or discarded evidence: %v (%+v)", boundary, v, obs)
			}
			// A second scan after the refused retries sees the same evidence.
			if again := productionInventoryScan(&putBackInventory{snapshots: g.snapshots}); !reflect.DeepEqual(again, obs.inventory) {
				t.Fatalf("inventory changed after refused retries: %#v", again)
			}
		})
	}
}

func TestPutBackAbsenceCrashIncompleteInventoryStaysExplicit(t *testing.T) {
	for _, boundary := range absenceCrashBoundaries {
		t.Run(boundary, func(t *testing.T) {
			g := newAbsenceCrashRig(t, boundary)
			unknown := filepath.Join(g.stateDir, snapshotDirectory, "private-unrecognized")
			if err := os.WriteFile(unknown, []byte("DO_NOT_DELETE"), 0o600); err != nil {
				t.Fatal(err)
			}
			g.evidence = putBackStateBytes(t, g.stateDir)
			obs := g.observe(t, productionInventoryScan, nil)
			if obs.inventory.Status != putBackInventoryIncomplete {
				t.Fatalf("unrecognized evidence reported as a verified inventory: %#v", obs.inventory)
			}
			if len(obs.retries) == 0 {
				t.Fatal("incomplete inventory left no retry to check")
			}
			if v := g.violations(t, obs); len(v) != 0 {
				t.Fatalf("incomplete inventory weakened the crashed attempt: %v (%+v)", v, obs)
			}
			if raw, err := os.ReadFile(unknown); err != nil || string(raw) != "DO_NOT_DELETE" {
				t.Fatal("inventory touched unrecognized evidence")
			}
		})
	}
}

// The controls are recovery views or evidence losses that this test exists to
// catch; each must be named by the same checks that pass above.
func TestPutBackAbsenceCrashInventoryNegativeControls(t *testing.T) {
	for _, boundary := range []string{"mutated", "namespace-synced"} {
		t.Run("displaced-retention-removed/"+boundary, func(t *testing.T) {
			g := newAbsenceCrashRig(t, boundary)
			obs := g.observe(t, productionInventoryScan, func() {
				for _, name := range []string{"displaced", "retained-displaced"} {
					if err := os.Remove(g.attemptPath(name)); err != nil {
						t.Fatal(err)
					}
				}
			})
			if v := g.violations(t, obs); !slices.Contains(v, absenceCrashDisplacedLost) {
				t.Fatalf("displaced-removal control not caught as %s: %v", absenceCrashDisplacedLost, v)
			}
		})
	}
	t.Run("displaced-retention-emptied", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "mutated")
		obs := g.observe(t, productionInventoryScan, func() {
			if err := os.Truncate(g.attemptPath("displaced"), 0); err != nil {
				t.Fatal(err)
			}
		})
		if v := g.violations(t, obs); !slices.Contains(v, absenceCrashDisplacedLost) {
			t.Fatalf("displaced-emptying control not caught: %v", v)
		}
	})
	t.Run("live-absence-as-empty-file", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "namespace-synced")
		obs := g.observe(t, productionInventoryScan, func() {
			if err := os.WriteFile(filepath.Join(g.sourceDir, g.w.path), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		})
		if v := g.violations(t, obs); !slices.Contains(v, absenceCrashLiveUnknown) {
			t.Fatalf("empty-file live control not caught: %v", v)
		}
	})
	for _, boundary := range absenceCrashBoundaries {
		t.Run("original-absence-binding-removed/"+boundary, func(t *testing.T) {
			g := newAbsenceCrashRig(t, boundary)
			// Drop the snapshot that records the original absence.
			if err := os.Remove(filepath.Join(g.stateDir, snapshotDirectory, g.original.binding.name())); err != nil {
				t.Fatal(err)
			}
			obs := g.observe(t, productionInventoryScan, nil)
			v := g.violations(t, obs)
			for _, name := range []string{absenceCrashAbsenceLost, absenceCrashEvidenceChanged} {
				if !slices.Contains(v, name) {
					t.Fatalf("absence-removal control not caught as %s: %v", name, v)
				}
			}
		})
	}
	t.Run("absence-as-empty-digest", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "mutated")
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			for i := range got.Entries {
				got.Entries[i].Original.binding.Version = versionOf("")
			}
			return got
		}, nil)
		v := g.violations(t, obs)
		for _, name := range []string{absenceCrashAbsenceLost, absenceCrashMissingIdentity} {
			if !slices.Contains(v, name) {
				t.Fatalf("empty-digest control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("incomplete-treated-as-empty", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "namespace-synced")
		if err := os.WriteFile(filepath.Join(g.stateDir, snapshotDirectory, "private-unrecognized"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		g.evidence = putBackStateBytes(t, g.stateDir)
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			if got := p.scan("scope", inventoryTestLimits); got.Status == putBackInventoryComplete {
				return got
			}
			return putBackInventoryResult{Status: putBackInventoryComplete}
		}, nil)
		v := g.violations(t, obs)
		for _, name := range []string{absenceCrashEmptyInventory, absenceCrashMissingIdentity, absenceCrashRetryAllowed} {
			if !slices.Contains(v, name) {
				t.Fatalf("incomplete-as-empty control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("unknown-status", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "mutated")
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			got.Status = ""
			return got
		}, nil)
		if v := g.violations(t, obs); !slices.Contains(v, absenceCrashUnknownInventory) {
			t.Fatalf("unknown-status control not caught: %v", v)
		}
	})
	t.Run("attempt-cleaned-up", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "before-mutation")
		// Cleanup that trusted the scan drops the attempt; the live name
		// keeps the bytes, but the attempt and its retained link are gone.
		obs := g.observe(t, productionInventoryScan, func() {
			if err := os.RemoveAll(g.attemptPath(".")); err != nil {
				t.Fatal(err)
			}
		})
		v := g.violations(t, obs)
		for _, name := range []string{absenceCrashDisplacedLost, absenceCrashAttemptChanged, absenceCrashEvidenceChanged} {
			if !slices.Contains(v, name) {
				t.Fatalf("cleanup control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("sentinel-removed", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "mutated")
		obs := g.observe(t, productionInventoryScan, func() {
			if err := os.Remove(filepath.Join(g.sourceDir, "notes/untracked")); err != nil {
				t.Fatal(err)
			}
		})
		if v := g.violations(t, obs); !slices.Contains(v, absenceCrashSentinelChanged) {
			t.Fatalf("sentinel control not caught: %v", v)
		}
	})
	t.Run("checks-pass-without-control", func(t *testing.T) {
		g := newAbsenceCrashRig(t, "mutated")
		if v := g.violations(t, g.observe(t, productionInventoryScan, nil)); len(v) != 0 {
			t.Fatalf("control setup alone fails the checks: %v", v)
		}
	})
}
