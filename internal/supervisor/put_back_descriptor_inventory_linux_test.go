package supervisor

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
)

// These tests carry the open-descriptor race past the restore primitive into
// recovery: after a writer that kept a descriptor to the displaced inode
// changed it at the mutation seam, a reopened recovery view must neither
// certify the changed retained bytes as the prepared displaced version nor
// discard them, and an ordinary retry must stay refused.

const (
	descriptorClassificationChanged = "inventory-classification-changed"
	descriptorRetainedCertified     = "retained-bytes-certified"
	descriptorRetryAllowed          = "retry-not-refused"
	descriptorHistoryChanged        = "attempt-history-changed"
	descriptorRetentionLost         = "retention-link-lost"
	descriptorMarkerLost            = "late-marker-lost"
	descriptorRestoredChanged       = "restored-original-changed"
	descriptorSentinelChanged       = "untracked-sentinel-changed"
	descriptorSecondChanged         = "second-preparation-changed"
	descriptorEvidenceChanged       = "recovery-evidence-changed"
)

var (
	descriptorOriginal   = []byte("original\x00\xff\r\n")
	descriptorDisplaced  = []byte("displaced\x00\xfe\r\n")
	descriptorLateMarker = []byte("LATE_DESCRIPTOR_MARKER_2805\x00\xfd\r\n")
	descriptorSecondWas  = []byte("second original\x00\xfc")
	descriptorSecondNow  = []byte("second displaced\x00\xfb")
)

// descriptorSecond is an unrelated preparation in the same scope whose files
// recovery must leave alone.
type descriptorSecond struct {
	ref      putBackRef
	original snapshotRef
	w        placing
	current  string
}

// descriptorInventoryRig is a disposable source/state pair after one restore
// exchanged the original back while a writer descriptor changed the displaced
// inode. Every handle the restore used is then dropped and reopened.
type descriptorInventoryRig struct {
	putBackFixture
	ref      putBackRef
	second   descriptorSecond
	attempt  string
	writer   *os.File               // still open to the retained displaced inode
	identity os.FileInfo            // that inode, as the writer sees it
	baseline putBackInventoryResult // the production scan before the restore
	evidence map[string][]byte      // private state right after the restore
	secondBy map[string][]byte      // the second preparation's live bytes
}

func newDescriptorInventoryRig(t *testing.T, incomplete bool) descriptorInventoryRig {
	t.Helper()
	f := newPutBackRestoreFixture(t, descriptorOriginal, false, descriptorDisplaced, false)
	ref := f.prepare(t)
	second := descriptorSecond{w: f.put(t, "notes/second", descriptorSecondWas)}
	var err error
	if second.original, err = f.snapshots.prepare(f.source, "scope", second.w); err != nil {
		t.Fatal(err)
	}
	second.current = f.put(t, second.w.path, descriptorSecondNow).was
	if second.ref, err = f.preparations.prepare(f.source, second.original, "scope", second.w, second.current); err != nil {
		t.Fatal(err)
	}
	if incomplete {
		// Unrecognized private evidence makes the existing classification
		// explicitly incomplete; recovery must keep it so.
		if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, "private-unrecognized"), []byte("DO_NOT_DELETE"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	baseline := productionInventoryScan(&putBackInventory{snapshots: f.snapshots})
	wantStatus := putBackInventoryComplete
	if incomplete {
		wantStatus = putBackInventoryIncomplete
	}
	if baseline.Status != wantStatus || !incomplete && len(baseline.Entries) != 2 {
		t.Fatalf("fixture inventory is not the expected baseline: %#v", baseline)
	}

	writer, err := os.OpenFile(filepath.Join(f.sourceDir, f.w.path), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close() })
	identity, err := writer.Stat()
	if err != nil {
		t.Fatal(err)
	}
	r := putBackTestRestorer(f)
	wrote := false
	r.hook = func(at string) error {
		if at != "mutated" {
			return nil
		}
		wrote = true
		if err := writer.Truncate(0); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.WriteAt(descriptorLateMarker, 0); err != nil {
			t.Fatal(err)
		}
		return writer.Sync()
	}
	result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if !wrote || err == nil || !result.Mutated || result.Status != putBackRestoreUncertain || result.Attempt == "" {
		t.Fatalf("late descriptor write certified: %+v, %v", result, err)
	}
	g := descriptorInventoryRig{
		putBackFixture: f, ref: ref, second: second, attempt: result.Attempt,
		writer: writer, identity: identity, baseline: baseline,
		evidence: putBackStateBytes(t, f.stateDir),
		secondBy: map[string][]byte{second.w.path: descriptorSecondNow},
	}
	if v := g.recoverable(t); len(v) != 0 {
		t.Fatalf("restore did not leave the late marker retained: %v", v)
	}
	g.reopen(t)
	return g
}

// reopen drops the restore's snapshot, preparation and source handles and
// opens them again, as after a daemon restart.
func (g *descriptorInventoryRig) reopen(t *testing.T) {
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

func (g descriptorInventoryRig) retainedPath(name string) string {
	return filepath.Join(g.stateDir, putBackRestoreDirectory, g.attempt, name)
}

// recoverable names every way the files a reconciliation needs were lost or
// overwritten.
func (g descriptorInventoryRig) recoverable(t *testing.T) []string {
	t.Helper()
	var found []string
	retained, err := os.Stat(g.retainedPath("retained-displaced"))
	writerNow, writerErr := g.writer.Stat()
	if err != nil || writerErr != nil || !os.SameFile(g.identity, retained) || !os.SameFile(g.identity, writerNow) ||
		writerNow.Sys().(*syscall.Stat_t).Nlink != 2 {
		found = append(found, descriptorRetentionLost)
	}
	if raw, err := os.ReadFile(g.retainedPath("retained-displaced")); err != nil || !bytes.Equal(raw, descriptorLateMarker) {
		found = append(found, descriptorMarkerLost)
	}
	if raw, err := os.ReadFile(filepath.Join(g.sourceDir, g.w.path)); err != nil || !bytes.Equal(raw, descriptorOriginal) {
		found = append(found, descriptorRestoredChanged)
	}
	if raw, err := os.ReadFile(filepath.Join(g.sourceDir, "notes/untracked")); err != nil || string(raw) != "UNTRACKED_SENTINEL\x00\xff" {
		found = append(found, descriptorSentinelChanged)
	}
	for path, want := range g.secondBy {
		if raw, err := os.ReadFile(filepath.Join(g.sourceDir, path)); err != nil || !bytes.Equal(raw, want) {
			found = append(found, descriptorSecondChanged)
		}
	}
	second, err := g.preparations.read(g.second.ref, g.second.original, "scope", g.second.w, g.second.current)
	if err != nil || !bytes.Equal(second.Original, descriptorSecondWas) || !bytes.Equal(second.Displaced, descriptorSecondNow) {
		found = append(found, descriptorSecondChanged)
	}
	prepared, err := g.preparations.read(g.ref, g.original, "scope", g.w, g.current)
	if err != nil || !bytes.Equal(prepared.Original, descriptorOriginal) || !bytes.Equal(prepared.Displaced, descriptorDisplaced) {
		found = append(found, descriptorEvidenceChanged)
	}
	return found
}

// descriptorObservation is what one recovery pass saw and tried.
type descriptorObservation struct {
	inventory putBackInventoryResult
	retries   []putBackRestoreResult
	retryErrs []error
}

// observe runs a read-only scan of the reopened state and then the ordinary
// retries an operator trusting it might try: every returned preparation for
// the held path, the known preparation, and a fresh re-preparation. act, when
// set, runs between the scan and the retries.
func (g descriptorInventoryRig) observe(t *testing.T, scan func(*putBackInventory) putBackInventoryResult, act func()) descriptorObservation {
	t.Helper()
	var obs descriptorObservation
	inventory := &putBackInventory{snapshots: g.snapshots}
	obs.inventory = assertInventoryReadOnly(t, g.putBackFixture, func() putBackInventoryResult { return scan(inventory) })
	if act != nil {
		act()
	}
	r := putBackTestRestorer(g.putBackFixture)
	retry := func(ref putBackRef, original snapshotRef, current string) {
		got, err := r.restore(g.source, ref, original, "scope", g.w, current)
		obs.retries, obs.retryErrs = append(obs.retries, got), append(obs.retryErrs, err)
	}
	for _, entry := range obs.inventory.Entries {
		if entry.Preparation.binding.Original.Path == g.w.path {
			retry(entry.Preparation, entry.Original, entry.Preparation.binding.Current)
		}
	}
	retry(g.ref, g.original, g.current)
	if again, err := g.preparations.prepare(g.source, g.original, "scope", g.w, g.current); err == nil {
		retry(again, g.original, g.current)
	}
	return obs
}

// violations names every way the observation certified, hid or discarded the
// changed retained bytes. It returns names rather than failing, so negative
// controls can show that each protection is actually checked.
func (g descriptorInventoryRig) violations(t *testing.T, obs descriptorObservation) []string {
	t.Helper()
	var found []string
	add := func(names ...string) {
		for _, name := range names {
			if !slices.Contains(found, name) {
				found = append(found, name)
			}
		}
	}
	if !reflect.DeepEqual(obs.inventory, g.baseline) {
		add(descriptorClassificationChanged)
	}
	late := versionOf(string(descriptorLateMarker))
	for _, entry := range obs.inventory.Entries {
		if entry.Preparation.binding.Current == late || entry.Displaced.binding.Version == late || entry.Displaced.digest == late ||
			entry.Preparation == g.ref && entry.Displaced != g.baselineDisplaced() {
			add(descriptorRetainedCertified)
		}
	}
	if len(obs.retries) == 0 {
		add(descriptorRetryAllowed)
	}
	for i, retry := range obs.retries {
		if obs.retryErrs[i] == nil || retry.Status == putBackRestoreRestored || retry.Mutated || retry.RetentionLinked || retry.Attempt != "" {
			add(descriptorRetryAllowed)
		}
	}
	history, err := os.ReadDir(filepath.Join(g.stateDir, putBackRestoreDirectory))
	if err != nil || len(history) != 1 || history[0].Name() != g.attempt {
		add(descriptorHistoryChanged)
	}
	add(g.recoverable(t)...)
	if !reflect.DeepEqual(g.evidence, putBackStateBytes(t, g.stateDir)) {
		add(descriptorEvidenceChanged)
	}
	return found
}

// baselineDisplaced is the displaced identity the preparation recorded before
// the late write, as the pre-restore scan reported it.
func (g descriptorInventoryRig) baselineDisplaced() snapshotRef {
	for _, entry := range g.baseline.Entries {
		if entry.Preparation == g.ref {
			return entry.Displaced
		}
	}
	return snapshotRef{}
}

func TestPutBackDescriptorLateWriteSurvivesRecoveryInventory(t *testing.T) {
	for _, incomplete := range []bool{false, true} {
		name := "complete"
		if incomplete {
			name = "incomplete"
		}
		t.Run(name, func(t *testing.T) {
			g := newDescriptorInventoryRig(t, incomplete)
			first := g.observe(t, productionInventoryScan, nil)
			if len(first.retries) < 2 {
				t.Fatalf("ordinary retry not exercised: %+v", first)
			}
			if !incomplete && g.baselineDisplaced().digest == "" {
				t.Fatal("baseline inventory lost the prepared displaced identity")
			}
			if v := g.violations(t, first); len(v) != 0 {
				t.Fatalf("late descriptor work certified or discarded: %v (%#v)", v, first)
			}
			// Repeated recovery passes see the same evidence and change nothing.
			second := g.observe(t, productionInventoryScan, nil)
			if v := g.violations(t, second); len(v) != 0 || !reflect.DeepEqual(second.inventory, first.inventory) {
				t.Fatalf("repeated recovery changed the outcome: %v (%#v)", v, second)
			}
		})
	}
}

// The controls are compiling recovery views that make the mistakes this test
// exists to catch; each must be named by the same checks that pass above.
func TestPutBackDescriptorInventoryNegativeControls(t *testing.T) {
	t.Run("retained-bytes-accepted-as-verified", func(t *testing.T) {
		g := newDescriptorInventoryRig(t, false)
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			for i, entry := range got.Entries {
				if entry.Preparation == g.ref {
					// Re-derive the displaced identity from what the attempt
					// actually retained, as if it were the prepared version.
					entry.Displaced.binding.Version = versionOf(string(descriptorLateMarker))
					entry.Displaced.digest = versionOf(string(descriptorLateMarker))
					got.Entries[i] = entry
				}
			}
			return got
		}, nil)
		v := g.violations(t, obs)
		for _, name := range []string{descriptorRetainedCertified, descriptorClassificationChanged} {
			if !slices.Contains(v, name) {
				t.Fatalf("mismatch-accepting control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("incomplete-reported-complete", func(t *testing.T) {
		g := newDescriptorInventoryRig(t, true)
		obs := g.observe(t, func(p *putBackInventory) putBackInventoryResult {
			got := p.scan("scope", inventoryTestLimits)
			got.Status = putBackInventoryComplete
			return got
		}, nil)
		if v := g.violations(t, obs); !slices.Contains(v, descriptorClassificationChanged) {
			t.Fatalf("incomplete-as-complete control not caught: %v", v)
		}
	})
	t.Run("retention-link-dropped", func(t *testing.T) {
		g := newDescriptorInventoryRig(t, false)
		obs := g.observe(t, productionInventoryScan, func() {
			if err := os.Remove(g.retainedPath("retained-displaced")); err != nil {
				t.Fatal(err)
			}
		})
		v := g.violations(t, obs)
		for _, name := range []string{descriptorRetentionLost, descriptorMarkerLost, descriptorEvidenceChanged} {
			if !slices.Contains(v, name) {
				t.Fatalf("link-dropping control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("marker-overwritten-with-prepared", func(t *testing.T) {
		g := newDescriptorInventoryRig(t, false)
		obs := g.observe(t, productionInventoryScan, func() {
			// Reconciling the retained bytes to the prepared version.
			if err := os.WriteFile(g.retainedPath("retained-displaced"), descriptorDisplaced, 0o600); err != nil {
				t.Fatal(err)
			}
		})
		v := g.violations(t, obs)
		for _, name := range []string{descriptorMarkerLost, descriptorEvidenceChanged} {
			if !slices.Contains(v, name) {
				t.Fatalf("marker-overwriting control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("live-reverted-for-retry", func(t *testing.T) {
		g := newDescriptorInventoryRig(t, false)
		obs := g.observe(t, productionInventoryScan, func() {
			// A recovery view that treats the attempt as finished and puts the
			// prepared displaced version back makes the ordinary retry run.
			path := filepath.Join(g.sourceDir, g.w.path)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, descriptorDisplaced, 0o600); err != nil {
				t.Fatal(err)
			}
		})
		v := g.violations(t, obs)
		for _, name := range []string{descriptorRetryAllowed, descriptorHistoryChanged, descriptorEvidenceChanged} {
			if !slices.Contains(v, name) {
				t.Fatalf("retry-enabling control not caught as %s: %v", name, v)
			}
		}
	})
	t.Run("checks-pass-without-control", func(t *testing.T) {
		g := newDescriptorInventoryRig(t, false)
		if v := g.violations(t, g.observe(t, productionInventoryScan, nil)); len(v) != 0 {
			t.Fatalf("control setup alone fails the checks: %v", v)
		}
	})
}
