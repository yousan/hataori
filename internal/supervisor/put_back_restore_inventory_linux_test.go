package supervisor

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// These tests compose the restore primitive's retained-link refusal with the
// separately merged recovery inventory. The inventory reads only the snapshot
// directory, so a refused attempt must still surface its verifiable
// preparation identities (or an explicit incomplete/refused status), and the
// scan must never stand in for the reconciliation the attempt requires.

const (
	retainedEmptyInventory   = "empty-complete-inventory"
	retainedMissingIdentity  = "missing-preparation-identity"
	retainedUnknownInventory = "unknown-inventory-status"
	retainedRetryAllowed     = "retry-not-refused"
	retainedHistoryChanged   = "attempt-history-changed"
	retainedLinkLost         = "retained-link-lost"
	retainedEvidenceChanged  = "recovery-evidence-changed"
)

var retainedRestoreCurrent = []byte("current\x00\xfe\r\n")

// retainedRestoreRig is a disposable source/state pair after one restore was
// refused once it had linked the live inode into its private attempt. The
// private state and the source are then reopened, as after a daemon restart.
type retainedRestoreRig struct {
	putBackFixture
	ref      putBackRef
	attempt  string
	identity os.FileInfo       // the live inode the refused attempt retained
	evidence map[string][]byte // private state right after the refusal
}

func newRetainedRestoreRig(t *testing.T, original []byte, originalAbsent bool, fault string) retainedRestoreRig {
	t.Helper()
	f := newPutBackRestoreFixture(t, original, originalAbsent, retainedRestoreCurrent, false)
	ref := f.prepare(t)
	r := putBackTestRestorer(f)
	switch fault {
	case "link-error":
		// The link completes but its response is an error, as on a remote
		// filesystem: the attempt cannot claim the inode was untouched.
		r.linkFn = func(oldfd int, old string, newfd int, name string, flags int) error {
			if err := unix.Linkat(oldfd, old, newfd, name, flags); err != nil {
				t.Fatal(err)
			}
			return unix.EIO
		}
	default:
		r.hook = func(at string) error {
			if at == fault {
				return unix.EIO
			}
			return nil
		}
	}
	first, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if err == nil || first.Status != putBackRestoreRecoveryRequired || first.Mutated || first.Attempt == "" {
		t.Fatalf("fault %s did not leave a retained refusal: %+v, %v", fault, first, err)
	}
	identity, err := os.Stat(filepath.Join(f.sourceDir, f.w.path))
	if err != nil {
		t.Fatal(err)
	}
	retained, err := os.Stat(filepath.Join(f.stateDir, putBackRestoreDirectory, first.Attempt, "retained-displaced"))
	if err != nil || !os.SameFile(identity, retained) || identity.Sys().(*syscall.Stat_t).Nlink != 2 {
		t.Fatalf("fault %s did not retain the live inode privately", fault)
	}
	rig := retainedRestoreRig{f, ref, first.Attempt, identity, putBackStateBytes(t, f.stateDir)}
	rig.reopen(t)
	return rig
}

// reopen drops every handle the refused attempt used and opens the private
// state and the source again, so nothing in memory carries the refusal.
func (g *retainedRestoreRig) reopen(t *testing.T) {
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

// retainedRestoreObservation is what a recovery view saw of the rig.
type retainedRestoreObservation struct {
	inventory  putBackInventoryResult
	reprepared bool
	retries    []putBackRestoreResult
	retryErrs  []error
}

// violations names every way the observation hides or discards the retained
// attempt. It returns names rather than failing, so negative controls can show
// that each protection is actually checked.
func (g retainedRestoreRig) violations(t *testing.T, obs retainedRestoreObservation) []string {
	t.Helper()
	var found []string
	add := func(name string) {
		if !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	switch obs.inventory.Status {
	case putBackInventoryComplete:
		if len(obs.inventory.Entries) == 0 {
			add(retainedEmptyInventory)
		}
		if !g.inventoryHasPreparation(obs.inventory) {
			add(retainedMissingIdentity)
		}
	case putBackInventoryIncomplete, putBackInventoryRefused:
		// Explicitly not a completed recovery; entries are optional.
	default:
		add(retainedUnknownInventory)
	}
	if len(obs.retries) == 0 {
		add(retainedRetryAllowed)
	}
	for i, retry := range obs.retries {
		if obs.retryErrs[i] == nil || retry.Status != putBackRestoreRecoveryRequired || retry.Mutated || retry.RetentionLinked || retry.Attempt != "" {
			add(retainedRetryAllowed)
		}
	}
	history, err := os.ReadDir(filepath.Join(g.stateDir, putBackRestoreDirectory))
	if err != nil || len(history) != 1 || history[0].Name() != g.attempt {
		add(retainedHistoryChanged)
	}
	live, liveErr := os.Stat(filepath.Join(g.sourceDir, g.w.path))
	retained, retainedErr := os.Stat(filepath.Join(g.stateDir, putBackRestoreDirectory, g.attempt, "retained-displaced"))
	if liveErr != nil || retainedErr != nil || !os.SameFile(g.identity, live) || !os.SameFile(g.identity, retained) ||
		live.Sys().(*syscall.Stat_t).Nlink != 2 {
		add(retainedLinkLost)
	}
	if !reflect.DeepEqual(g.evidence, putBackStateBytes(t, g.stateDir)) {
		add(retainedEvidenceChanged)
	}
	return found
}

func (g retainedRestoreRig) inventoryHasPreparation(got putBackInventoryResult) bool {
	displaced := snapshotBinding{"scope", g.w.path, g.current}
	for _, entry := range got.Entries {
		if entry.Preparation == g.ref && entry.Original == g.original && entry.Displaced.binding == displaced && entry.Displaced.digest != "" {
			return true
		}
	}
	return false
}

// observe scans the reopened state and then tries ordinary restores with what
// the scan returned and with a fresh re-preparation, as an operator tool that
// trusted the scan might. act, when set, runs between the scan and the retries.
func (g retainedRestoreRig) observe(t *testing.T, scan func(*putBackInventory) putBackInventoryResult, act func()) retainedRestoreObservation {
	t.Helper()
	var obs retainedRestoreObservation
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
	// A control that let a retry restore leaves nothing current to prepare.
	if again, err := g.preparations.prepare(g.source, g.original, "scope", g.w, g.current); err == nil {
		obs.reprepared = true
		retry(again, g.original)
	}
	return obs
}

// assertRetainedRecoverable checks the bytes a reconciliation would need:
// the original (or its absence), the prepared and the actually retained
// displaced version, the live work and the unrelated sentinel.
func (g retainedRestoreRig) assertRetainedRecoverable(t *testing.T, original []byte, originalAbsent bool) {
	t.Helper()
	got, err := g.preparations.read(g.ref, g.original, "scope", g.w, g.current)
	if err != nil {
		t.Fatalf("prepared versions no longer recoverable: %v", err)
	}
	if got.OriginalAbsent != originalAbsent || !originalAbsent && (got.Original == nil || !bytes.Equal(got.Original, original)) {
		t.Fatalf("original changed: absent %t, %q", got.OriginalAbsent, got.Original)
	}
	wantVersion := ""
	if !originalAbsent {
		wantVersion = versionOf(string(original))
	}
	if g.original.binding.Version != wantVersion {
		t.Fatal("original absence and empty content are not kept apart")
	}
	if got.DisplacedAbsent || !bytes.Equal(got.Displaced, retainedRestoreCurrent) {
		t.Fatalf("prepared displaced version changed: %q", got.Displaced)
	}
	for _, path := range []string{
		filepath.Join(g.sourceDir, g.w.path),
		filepath.Join(g.stateDir, putBackRestoreDirectory, g.attempt, "retained-displaced"),
	} {
		if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, retainedRestoreCurrent) {
			t.Fatalf("displaced work changed at %s: %q, %v", filepath.Base(path), raw, err)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(g.sourceDir, "notes/untracked")); err != nil || string(raw) != "UNTRACKED_SENTINEL\x00\xff" {
		t.Fatal("unrelated sentinel changed")
	}
}

func productionInventoryScan(p *putBackInventory) putBackInventoryResult {
	return p.scan("scope", inventoryTestLimits)
}

func TestPutBackRestoreInventoryKeepsRetainedRefusal(t *testing.T) {
	originals := []struct {
		name    string
		content []byte
		absent  bool
	}{{"bytes", []byte("original\x00\xff\r\n"), false}, {"empty", []byte{}, false}, {"absent", nil, true}}
	for _, original := range originals {
		for _, fault := range []string{"displaced-linked", "displaced-retained", "before-mutation", "link-error"} {
			t.Run(original.name+"/"+fault, func(t *testing.T) {
				g := newRetainedRestoreRig(t, original.content, original.absent, fault)
				obs := g.observe(t, productionInventoryScan, nil)
				if !obs.reprepared || len(obs.retries) != 2 {
					t.Fatalf("ordinary retry and re-preparation not exercised: %+v", obs)
				}
				if obs.inventory.Status != putBackInventoryComplete || len(obs.inventory.Entries) != 1 || !g.inventoryHasPreparation(obs.inventory) {
					t.Fatalf("inventory lost the retained preparation: %#v", obs.inventory)
				}
				if v := g.violations(t, obs); len(v) != 0 {
					t.Fatalf("retained refusal hidden or discarded: %v (%+v)", v, obs)
				}
				// Inventory entries are identities only: no bodies, modes or
				// live-file metadata that snapshots never preserved.
				if encoded := fmt.Sprintf("%#v", obs.inventory); strings.Contains(encoded, "current\\x00") || strings.Contains(encoded, "original\\x00") {
					t.Fatalf("inventory carries retained bodies: %s", encoded)
				}
				g.assertRetainedRecoverable(t, original.content, original.absent)
				// A second scan after the refused retries sees the same evidence.
				if again := productionInventoryScan(&putBackInventory{snapshots: g.snapshots}); !reflect.DeepEqual(again, obs.inventory) {
					t.Fatalf("inventory changed after refused retries: %#v", again)
				}
			})
		}
	}
}

func TestPutBackRestoreInventoryIncompleteStaysExplicit(t *testing.T) {
	g := newRetainedRestoreRig(t, []byte("original"), false, "displaced-retained")
	unknown := filepath.Join(g.stateDir, snapshotDirectory, "private-unrecognized")
	if err := os.WriteFile(unknown, []byte("DO_NOT_DELETE"), 0o600); err != nil {
		t.Fatal(err)
	}
	g.evidence = putBackStateBytes(t, g.stateDir)
	obs := g.observe(t, productionInventoryScan, nil)
	if obs.inventory.Status != putBackInventoryIncomplete {
		t.Fatalf("unrecognized evidence reported as a verified inventory: %#v", obs.inventory)
	}
	if v := g.violations(t, obs); len(v) != 0 {
		t.Fatalf("incomplete inventory weakened the retained refusal: %v (%+v)", v, obs)
	}
	g.assertRetainedRecoverable(t, []byte("original"), false)
	if raw, err := os.ReadFile(unknown); err != nil || string(raw) != "DO_NOT_DELETE" {
		t.Fatal("inventory touched unrecognized evidence")
	}
}

// The controls are compiling recovery views that make the mistakes this test
// exists to catch; each must be named by the same checks that pass above.
func TestPutBackRestoreInventoryNegativeControls(t *testing.T) {
	t.Run("incomplete-treated-as-empty", func(t *testing.T) {
		g := newRetainedRestoreRig(t, []byte("original"), false, "before-mutation")
		if err := os.WriteFile(filepath.Join(g.stateDir, snapshotDirectory, "private-unrecognized"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		g.evidence = putBackStateBytes(t, g.stateDir)
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			if got.Status != putBackInventoryComplete {
				return putBackInventoryResult{Status: putBackInventoryComplete}
			}
			return got
		}, nil)
		if v := g.violations(t, obs); !slices.Contains(v, retainedEmptyInventory) || !slices.Contains(v, retainedMissingIdentity) {
			t.Fatalf("incomplete-as-empty control not caught: %v", v)
		}
	})
	t.Run("retained-entries-dropped", func(t *testing.T) {
		g := newRetainedRestoreRig(t, []byte{}, false, "displaced-linked")
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			got.Entries = nil
			return got
		}, nil)
		if v := g.violations(t, obs); !slices.Contains(v, retainedEmptyInventory) || !slices.Contains(v, retainedMissingIdentity) {
			t.Fatalf("entry-dropping control not caught: %v", v)
		}
	})
	t.Run("unknown-status", func(t *testing.T) {
		g := newRetainedRestoreRig(t, nil, true, "displaced-retained")
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			got.Status = ""
			return got
		}, nil)
		if v := g.violations(t, obs); !slices.Contains(v, retainedUnknownInventory) {
			t.Fatalf("unknown-status control not caught: %v", v)
		}
	})
	for _, original := range []struct {
		name    string
		content []byte
		absent  bool
	}{{"bytes", []byte("original"), false}, {"absent", nil, true}} {
		t.Run("retained-link-ignored/"+original.name, func(t *testing.T) {
			g := newRetainedRestoreRig(t, original.content, original.absent, "link-error")
			// A recovery view that ignores the retained link, as if the scan
			// had authorized removing it, lets the ordinary retry proceed.
			obs := g.observe(t, productionInventoryScan, func() {
				if err := os.Remove(filepath.Join(g.stateDir, putBackRestoreDirectory, g.attempt, "retained-displaced")); err != nil {
					t.Fatal(err)
				}
			})
			v := g.violations(t, obs)
			for _, name := range []string{retainedRetryAllowed, retainedHistoryChanged, retainedLinkLost} {
				if !slices.Contains(v, name) {
					t.Fatalf("link-ignoring control not caught as %s: %v", name, v)
				}
			}
		})
	}
	t.Run("checks-pass-without-control", func(t *testing.T) {
		g := newRetainedRestoreRig(t, []byte("original"), false, "link-error")
		if v := g.violations(t, g.observe(t, productionInventoryScan, nil)); len(v) != 0 {
			t.Fatalf("control setup alone fails the checks: %v", v)
		}
	})
}
