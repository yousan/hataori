package supervisor

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Only attempt observations are normalized inputs. All inventory evidence below
// comes from the production scanner over disposable Linux source/state roots.
func recoveryViewInventory(t *testing.T) (putBackFixture, putBackInventoryResult) {
	t.Helper()
	f := newPutBackFixture(t, false, false)
	ref := f.prepare(t)
	got := (&putBackInventory{snapshots: f.snapshots}).scan("scope", inventoryTestLimits)
	if got.Status != putBackInventoryComplete || len(got.Entries) != 1 || got.Entries[0].Preparation != ref {
		t.Fatalf("fixture inventory = %#v", got)
	}
	return f, got
}

func normalizedRecoveryAttempt(entry putBackInventoryEntry, status putBackRestoreStatus) putBackRecoveryAttempt {
	identity := "restore-" + strings.Repeat("a", 32)
	result := putBackRestoreResult{Status: status, Attempt: identity}
	if status == putBackRestoreRestored {
		result.Mutated = true
		result.RetentionLinked = entry.Displaced.binding.Version != ""
		if entry.Original.binding.Version == "" && entry.Displaced.binding.Version == "" {
			identity, result.Attempt, result.Mutated = "", "", false
		}
	}
	return putBackRecoveryAttempt{entry, identity, result}
}

func TestPutBackRecoveryViewInventoryDistinctions(t *testing.T) {
	f, complete := recoveryViewInventory(t)
	if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, "interrupted"), []byte("private unfinished work"), 0o600); err != nil {
		t.Fatal(err)
	}
	incomplete := (&putBackInventory{snapshots: f.snapshots}).scan("scope", inventoryTestLimits)
	if incomplete.Status != putBackInventoryIncomplete || !reflect.DeepEqual(incomplete.Entries, complete.Entries) {
		t.Fatalf("fixture incomplete inventory = %#v", incomplete)
	}
	refused := (&putBackInventory{snapshots: f.snapshots}).scan("", inventoryTestLimits)
	beforeState, beforeSource := putBackStateBytes(t, f.stateDir), putBackStateBytes(t, f.sourceDir)
	// The projection cannot depend on open source or state handles.
	f.source.Close()
	f.snapshots.state.Close()
	for _, tc := range []struct {
		name      string
		inventory *putBackInventoryResult
		want      putBackRecoveryInventoryStatus
		entries   []putBackInventoryEntry
	}{
		{"complete", &complete, putBackRecoveryInventoryComplete, complete.Entries},
		{"incomplete", &incomplete, putBackRecoveryInventoryIncomplete, complete.Entries},
		{"refused", &refused, putBackRecoveryInventoryRefused, nil},
		{"unavailable", nil, putBackRecoveryInventoryUnavailable, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := projectPutBackRecovery("scope", tc.inventory, nil)
			if got.Inventory != tc.want || !reflect.DeepEqual(got.Entries, tc.entries) || got.Outcome != "unknown" || got.Attempt != "" {
				t.Fatalf("projection = %#v", got)
			}
			for _, secret := range []string{"original\\x00", "displaced\\x00", "private unfinished work", "unrelated untracked content"} {
				if strings.Contains(fmt.Sprintf("%#v", got), secret) {
					t.Fatalf("projection includes file content: %q", secret)
				}
			}
		})
	}
	if !reflect.DeepEqual(beforeState, putBackStateBytes(t, f.stateDir)) || !reflect.DeepEqual(beforeSource, putBackStateBytes(t, f.sourceDir)) {
		t.Fatal("projection changed source or private evidence")
	}
	view := projectPutBackRecovery("scope", &complete, nil)
	view.Entries[0] = putBackInventoryEntry{}
	if complete.Entries[0].Preparation == (putBackRef{}) {
		t.Fatal("projection aliases the input inventory")
	}
}

// Named regression: removing either distinction must fail even when the live
// name appears restored. A complete scan also cannot reconcile retained state.
func TestPutBackRecoveryViewIncompleteAndRetainedNeverBecomeRestored(t *testing.T) {
	f, complete := recoveryViewInventory(t)
	if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, "interrupted"), []byte("retain"), 0o600); err != nil {
		t.Fatal(err)
	}
	incomplete := (&putBackInventory{snapshots: f.snapshots}).scan("scope", inventoryTestLimits)
	refused := (&putBackInventory{snapshots: f.snapshots}).scan("", inventoryTestLimits)
	// Simulate a live name that now looks original, without changing the
	// supplied uncertain attempt fact. No restore operation is invoked here.
	f.put(t, f.w.path, []byte("original\x00\xff\r\n"))
	for _, inventory := range []*putBackInventoryResult{&complete, &incomplete, &refused, nil} {
		for _, status := range []putBackRestoreStatus{putBackRestoreRecoveryRequired, putBackRestoreUncertain} {
			attempt := normalizedRecoveryAttempt(complete.Entries[0], status)
			got := projectPutBackRecovery("scope", inventory, &attempt)
			if !got.ReconciliationRequired || got.Outcome == putBackRestoreRestored {
				t.Fatalf("retained attempt presented as recovered: %#v", got)
			}
			if inventory == &incomplete && (got.Inventory != putBackRecoveryInventoryIncomplete || got.Outcome != status) {
				t.Fatalf("incomplete or retained distinction lost: %#v", got)
			}
			if got.Attempt != attempt.Identity {
				t.Fatal("preceding attempt identity lost")
			}
		}
	}
}

func TestPutBackRecoveryViewEmptyInventoryProvesNoRestoration(t *testing.T) {
	_, complete := recoveryViewInventory(t)
	emptyFixture := newSnapshotFixture(t)
	dir, err := emptyFixture.snapshots.open(true)
	if err != nil {
		t.Fatal(err)
	}
	dir.Close()
	empty := (&putBackInventory{snapshots: emptyFixture.snapshots}).scan("scope", inventoryTestLimits)
	if empty.Status != putBackInventoryComplete || len(empty.Entries) != 0 {
		t.Fatalf("fixture empty scan = %#v", empty)
	}
	if got := projectPutBackRecovery("scope", &empty, nil); got.Outcome != "unknown" || len(got.Entries) != 0 {
		t.Fatalf("empty scan claims restoration: %#v", got)
	}
	for _, status := range []putBackRestoreStatus{putBackRestoreRestored, putBackRestoreRecoveryRequired, putBackRestoreUncertain} {
		attempt := normalizedRecoveryAttempt(complete.Entries[0], status)
		got := projectPutBackRecovery("scope", &empty, &attempt)
		if got.Outcome != putBackRestoreRefused || got.Attempt != attempt.Identity || !got.ReconciliationRequired {
			t.Fatalf("empty scan adopted an attempt: %#v", got)
		}
	}
}

func TestPutBackRecoveryViewOriginalAbsenceDiffersFromEmptyContent(t *testing.T) {
	var entries []putBackInventoryEntry
	for _, absent := range []bool{true, false} {
		f := newPutBackFixture(t, true, false)
		if !absent {
			f.w = f.put(t, "notes/empty-original", nil)
			var err error
			f.original, err = f.snapshots.prepare(f.source, "scope", f.w)
			if err != nil {
				t.Fatal(err)
			}
			f.current = f.put(t, f.w.path, []byte("displaced empty original")).was
		}
		f.prepare(t)
		inventory := (&putBackInventory{snapshots: f.snapshots}).scan("scope", inventoryTestLimits)
		got := projectPutBackRecovery("scope", &inventory, nil)
		if got.Inventory != putBackRecoveryInventoryComplete || len(got.Entries) != 1 || got.Entries[0].Original != f.original {
			t.Fatalf("original identity lost: %#v", got)
		}
		entries = append(entries, got.Entries[0])
	}
	if entries[0].Original.binding.Version != "" || entries[1].Original.binding.Version != versionOf("") {
		t.Fatal("absence collapsed into empty-file content")
	}
}

func TestPutBackRecoveryViewMatchesExactSuppliedAttempt(t *testing.T) {
	_, inventory := recoveryViewInventory(t)
	entry := inventory.Entries[0]
	for _, kind := range []string{"preparation", "original", "displaced", "scope", "attempt", "long-attempt", "unknown-outcome", "retained-flag", "mutated-flag", "restored", "refused", "no-new-attempt"} {
		t.Run(kind, func(t *testing.T) {
			attempt := normalizedRecoveryAttempt(entry, putBackRestoreRestored)
			want := putBackRestoreRefused
			reconcile := false
			switch kind {
			case "preparation":
				attempt.Evidence.Preparation.digest = versionOf("different preparation")
			case "original":
				attempt.Evidence.Original.digest = versionOf("different original")
			case "displaced":
				attempt.Evidence.Displaced.digest = versionOf("different displaced")
			case "scope":
				attempt.Evidence.Original.binding.Scope = "different-scope"
			case "attempt":
				attempt.Result.Attempt = "restore-" + strings.Repeat("b", 32)
			case "long-attempt":
				attempt.Identity = strings.Repeat("PRIVATE_UNKNOWN_IDENTITY", 1000)
				attempt.Result.Attempt = attempt.Identity
			case "unknown-outcome":
				attempt.Result.Status, want = "unknown-future-outcome", "unknown"
				attempt.Result.Mutated, attempt.Result.RetentionLinked = false, false
			case "retained-flag", "mutated-flag":
				attempt.Result.Status, want, reconcile = putBackRestoreRefused, putBackRestoreRefused, true
				attempt.Result.RetentionLinked = kind == "retained-flag"
				attempt.Result.Mutated = kind == "mutated-flag"
			case "restored":
				attempt.Result.Mutated, attempt.Result.RetentionLinked, want = true, true, putBackRestoreRestored
			case "refused":
				attempt.Result.Status = putBackRestoreRefused
				attempt.Result.Mutated, attempt.Result.RetentionLinked = false, false
			case "no-new-attempt":
				attempt.Result.Status, want, reconcile = putBackRestoreRecoveryRequired, putBackRestoreRecoveryRequired, true
				attempt.Identity, attempt.Result.Attempt = "", ""
				attempt.Result.Mutated, attempt.Result.RetentionLinked = false, false
			}
			// A rejected restored claim already asserts a completed mutation.
			if want != putBackRestoreRestored && (attempt.Result.Mutated || attempt.Result.RetentionLinked || attempt.Result.Status == putBackRestoreRestored) {
				reconcile = true
			}
			got := projectPutBackRecovery("scope", &inventory, &attempt)
			if got.Outcome != want || got.ReconciliationRequired != reconcile {
				t.Fatalf("projection = %#v", got)
			}
			if len(got.Attempt) > len("restore-")+32 || strings.Contains(fmt.Sprintf("%#v", got), "PRIVATE_UNKNOWN") {
				t.Fatal("unbounded identity escaped")
			}
		})
	}
	// A mismatched observation must not erase an independently supplied risk.
	attempt := normalizedRecoveryAttempt(entry, putBackRestoreUncertain)
	attempt.Evidence.Preparation.digest = versionOf("wrong")
	if got := projectPutBackRecovery("scope", &inventory, &attempt); got.Outcome != putBackRestoreRefused || !got.ReconciliationRequired || got.Attempt != attempt.Identity {
		t.Fatalf("mismatched uncertainty accepted or erased: %#v", got)
	}
	attempt.Evidence = entry
	attempt.Evidence.Original.digest = versionOf("mismatched original")
	if got := projectPutBackRecovery("scope", &inventory, &attempt); got.Outcome != putBackRestoreRefused || !got.ReconciliationRequired || got.Attempt != "" {
		t.Fatalf("invalid same-scope evidence erased uncertainty: %#v", got)
	}
}

func TestPutBackRecoveryViewSuccessMustMatchPrimitiveShape(t *testing.T) {
	for _, originalAbsent := range []bool{false, true} {
		for _, displacedAbsent := range []bool{false, true} {
			f := newPutBackFixture(t, originalAbsent, displacedAbsent)
			f.prepare(t)
			inventory := (&putBackInventory{snapshots: f.snapshots}).scan("scope", inventoryTestLimits)
			if inventory.Status != putBackInventoryComplete || len(inventory.Entries) != 1 {
				t.Fatalf("fixture inventory = %#v", inventory)
			}
			attempt := normalizedRecoveryAttempt(inventory.Entries[0], putBackRestoreRestored)
			if got := projectPutBackRecovery("scope", &inventory, &attempt); got.Outcome != putBackRestoreRestored || got.ReconciliationRequired {
				t.Fatalf("valid normalized success refused: %#v", got)
			}
			for _, field := range []string{"attempt", "mutation", "retention"} {
				bad := attempt
				switch field {
				case "attempt":
					bad.Identity = ""
					if attempt.Identity == "" {
						bad.Identity = "restore-" + strings.Repeat("b", 32)
					}
					bad.Result.Attempt = bad.Identity
				case "mutation":
					bad.Result.Mutated = !bad.Result.Mutated
				case "retention":
					bad.Result.RetentionLinked = !bad.Result.RetentionLinked
				}
				got := projectPutBackRecovery("scope", &inventory, &bad)
				if got.Outcome != putBackRestoreRefused || !got.ReconciliationRequired {
					t.Fatalf("contradictory %s success accepted: %#v", field, got)
				}
			}
		}
	}
}

func TestPutBackRecoveryViewSuppliedLocatorRequiresAuthenticatedScope(t *testing.T) {
	_, inventory := recoveryViewInventory(t)
	attempt := normalizedRecoveryAttempt(inventory.Entries[0], putBackRestoreUncertain)
	for _, scan := range []*putBackInventoryResult{&inventory, nil} {
		for _, scope := range []string{"foreign-scope", ""} {
			got := projectPutBackRecovery(scope, scan, &attempt)
			if got.Outcome != putBackRestoreRefused || got.Attempt != "" || len(got.Entries) != 0 || !got.ReconciliationRequired {
				t.Fatalf("foreign-scope locator or evidence exposed, or uncertain risk erased: %#v", got)
			}
		}
	}
}

// A rejected input must never look like a clean primitive refusal when the
// supplied facts claim or leave open a namespace mutation.
func TestPutBackRecoveryViewRejectedInputKeepsClaimedRisk(t *testing.T) {
	_, inventory := recoveryViewInventory(t)
	entry := inventory.Entries[0]
	clean := normalizedRecoveryAttempt(entry, putBackRestoreRefused)
	clean.Result.Attempt, clean.Identity = "", ""
	if got := projectPutBackRecovery("scope", &inventory, &clean); got.Outcome != putBackRestoreRefused || got.ReconciliationRequired {
		t.Fatalf("clean primitive refusal reports risk: %#v", got)
	}
	for _, kind := range []string{"zero-preparation", "invalid-scope", "restored-without-mutation"} {
		t.Run(kind, func(t *testing.T) {
			scope := "scope"
			attempt := normalizedRecoveryAttempt(entry, putBackRestoreUncertain)
			switch kind {
			case "zero-preparation":
				attempt.Evidence.Preparation = putBackRef{}
			case "invalid-scope":
				scope = ""
			case "restored-without-mutation":
				attempt = normalizedRecoveryAttempt(entry, putBackRestoreRestored)
				attempt.Result.Mutated, attempt.Result.RetentionLinked = false, false
			}
			got := projectPutBackRecovery(scope, &inventory, &attempt)
			if got.Outcome != putBackRestoreRefused || !got.ReconciliationRequired {
				t.Fatalf("rejected %s input reads as clean refusal: %#v", kind, got)
			}
		})
	}
}

func TestPutBackRecoveryViewUnknownAndOversizedInventoryRefuse(t *testing.T) {
	_, inventory := recoveryViewInventory(t)
	attempt := normalizedRecoveryAttempt(inventory.Entries[0], putBackRestoreRestored)
	for _, kind := range []string{"unknown", "refused-with-entries", "oversized"} {
		// Labelled negative mutations of application-owned scan facts; these
		// are not additional filesystem or service evidence.
		bad := inventory
		switch kind {
		case "unknown":
			bad.Status = "future-status"
		case "refused-with-entries":
			bad.Status = putBackInventoryRefused
		case "oversized":
			bad.Entries = make([]putBackInventoryEntry, 4097)
		}
		got := projectPutBackRecovery("scope", &bad, &attempt)
		if got.Inventory != putBackRecoveryInventoryRefused || len(got.Entries) != 0 || got.Outcome != putBackRestoreRefused {
			t.Fatalf("%s inventory accepted: %#v", kind, got)
		}
	}
}
