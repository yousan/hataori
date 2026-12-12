package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func newPutBackRestoreFixture(t *testing.T, before []byte, beforeAbsent bool, current []byte, currentAbsent bool) putBackFixture {
	t.Helper()
	f := newSnapshotFixture(t)
	w := placing{path: "notes/held"}
	f.put(t, "notes/untracked", []byte("UNTRACKED_SENTINEL\x00\xff"))
	if !beforeAbsent {
		w = f.put(t, w.path, before)
	}
	original, err := f.snapshots.prepare(f.source, "scope", w)
	if err != nil {
		t.Fatal(err)
	}
	version := ""
	if currentAbsent {
		if !beforeAbsent {
			if err := os.Remove(filepath.Join(f.sourceDir, w.path)); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		version = f.put(t, w.path, current).was
	}
	return putBackFixture{f, &putBackPreparations{snapshots: f.snapshots}, original, w, version}
}

func putBackTestRestorer(f putBackFixture) *putBackRestore {
	return &putBackRestore{preparations: f.preparations, serialize: func(run func() error) error { return run() }}
}

func assertPutBackRestoreEvidence(t *testing.T, f putBackFixture, ref putBackRef, before map[string][]byte) {
	t.Helper()
	after := putBackStateBytes(t, f.stateDir)
	for path, content := range before {
		if !bytes.Equal(content, after[path]) {
			t.Fatalf("existing recovery evidence changed: %s", filepath.Base(path))
		}
	}
	if _, err := f.preparations.read(ref, f.original, "scope", f.w, f.current); err != nil {
		t.Fatal("prepared versions no longer recoverable")
	}
	sentinel, err := os.ReadFile(filepath.Join(f.sourceDir, "notes/untracked"))
	if err != nil || string(sentinel) != "UNTRACKED_SENTINEL\x00\xff" {
		t.Fatal("untracked sentinel changed")
	}
}

func TestPutBackRestoreBytesAbsenceAndEmpty(t *testing.T) {
	for _, beforeAbsent := range []bool{false, true} {
		for _, currentAbsent := range []bool{false, true} {
			for _, content := range [][]byte{{}, []byte("exact\x00\xff\r\n")} {
				f := newPutBackRestoreFixture(t, content, beforeAbsent, []byte("displaced\x00\xfe"), currentAbsent)
				ref := f.prepare(t)
				stateBefore := putBackStateBytes(t, f.stateDir)
				r := putBackTestRestorer(f)
				result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
				if err != nil || result.Status != putBackRestoreRestored {
					t.Fatalf("restore = %+v, %v (absence %t/%t)", result, err, beforeAbsent, currentAbsent)
				}
				raw, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path))
				if beforeAbsent {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatal("original absence not restored")
					}
				} else if err != nil || !bytes.Equal(raw, content) {
					t.Fatal("original exact bytes not restored")
				}
				if !currentAbsent {
					path := filepath.Join(f.stateDir, putBackRestoreDirectory, result.Attempt, "retained-displaced")
					if raw, err := os.ReadFile(path); err != nil || string(raw) != "displaced\x00\xfe" {
						t.Fatal("actual displaced inode not retained privately")
					}
				}
				assertPutBackRestoreEvidence(t, f, ref, stateBefore)
			}
		}
	}
}

func TestPutBackRestoreRetainedRefusalRequiresRecoveryOnRetry(t *testing.T) {
	for _, originalAbsent := range []bool{false, true} {
		for _, boundary := range []string{"displaced-linked", "displaced-retained", "before-mutation", "live-sync"} {
			t.Run(boundary+fmt.Sprint(originalAbsent), func(t *testing.T) {
				f := newPutBackRestoreFixture(t, []byte("original"), originalAbsent, []byte("current"), false)
				ref := f.prepare(t)
				before := putBackStateBytes(t, f.stateDir)
				live, err := os.Open(filepath.Join(f.sourceDir, f.w.path))
				if err != nil {
					t.Fatal(err)
				}
				defer live.Close()
				identity, err := live.Stat()
				if err != nil {
					t.Fatal(err)
				}
				r := putBackTestRestorer(f)
				r.hook = func(at string) error {
					if at == boundary {
						return unix.EIO
					}
					return nil
				}
				if boundary == "live-sync" {
					r.syncFn = func(file *os.File) error {
						if file.Name() == "held" {
							return unix.EIO
						}
						return file.Sync()
					}
				}
				first, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
				if err == nil || first.Status != putBackRestoreStatus("recovery-required") || first.Mutated || first.Attempt == "" || !first.RetentionLinked {
					t.Fatalf("retention side effect hidden: %+v, %v", first, err)
				}
				retainedPath := filepath.Join(f.stateDir, putBackRestoreDirectory, first.Attempt, "retained-displaced")
				retained, err := os.Stat(retainedPath)
				if err != nil || !os.SameFile(identity, retained) {
					t.Fatal("retained inode lost")
				}
				if st, err := live.Stat(); err != nil || st.Sys().(*syscall.Stat_t).Nlink != 2 {
					t.Fatal("test did not exercise a retained live hardlink")
				}
				afterFirst := putBackStateBytes(t, f.stateDir)
				r.hook, r.syncFn = nil, nil
				for i := 0; i < 2; i++ {
					if i == 1 {
						ref = f.prepare(t)
					}
					retry, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
					if err == nil || retry.Status != putBackRestoreStatus("recovery-required") || retry.Mutated || retry.Attempt != "" || retry.RetentionLinked {
						t.Fatalf("retry silently refused or adopted links: %+v, %v", retry, err)
					}
				}
				if !reflect.DeepEqual(afterFirst, putBackStateBytes(t, f.stateDir)) {
					t.Fatal("retry modified recovery history")
				}
				if raw, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path)); err != nil || string(raw) != "current" {
					t.Fatal("refusal changed public bytes")
				}
				assertPutBackRestoreEvidence(t, f, ref, before)
			})
		}
	}
}

func TestPutBackRestoreAmbiguousRetentionErrorRequiresRecovery(t *testing.T) {
	f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
	ref := f.prepare(t)
	r := putBackTestRestorer(f)
	r.linkFn = func(oldfd int, old string, newfd int, name string, flags int) error {
		if err := unix.Linkat(oldfd, old, newfd, name, flags); err != nil {
			t.Fatal(err)
		}
		return unix.EIO // The retention inode changed despite the error response.
	}
	before := putBackStateBytes(t, f.stateDir)
	result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if err == nil || result.Status != putBackRestoreRecoveryRequired || result.RetentionLinked || result.Mutated || result.Attempt == "" {
		t.Fatalf("ambiguous link reported safe: %+v, %v", result, err)
	}
	public, err := os.Stat(filepath.Join(f.sourceDir, f.w.path))
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.Stat(filepath.Join(f.stateDir, putBackRestoreDirectory, result.Attempt, "retained-displaced"))
	if err != nil || !os.SameFile(public, private) {
		t.Fatal("ambiguous retention evidence lost")
	}
	r.linkFn = nil
	after := putBackStateBytes(t, f.stateDir)
	retry, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if err == nil || retry.Status != putBackRestoreRecoveryRequired || retry.Attempt != "" || retry.RetentionLinked || retry.Mutated {
		t.Fatalf("ambiguous retention retried: %+v, %v", retry, err)
	}
	if !reflect.DeepEqual(after, putBackStateBytes(t, f.stateDir)) {
		t.Fatal("retry changed ambiguous evidence")
	}
	assertPutBackRestoreEvidence(t, f, ref, before)
}

func TestPutBackRestoreRequiresExactBindingAndBoundary(t *testing.T) {
	for _, kind := range []string{"scope", "path", "current", "original", "preparation", "missing-boundary", "uncalled-boundary", "swallowed-error", "hardlink", "symlink", "stale"} {
		t.Run(kind, func(t *testing.T) {
			f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
			ref := f.prepare(t)
			r := putBackTestRestorer(f)
			scope, w, current, original, preparation := "scope", f.w, f.current, f.original, ref
			target := filepath.Join(f.sourceDir, f.w.path)
			switch kind {
			case "scope":
				scope = "other"
			case "path":
				w.path = "notes/other"
			case "current":
				current = versionOf("wrong")
			case "original":
				original.digest = versionOf("wrong")
			case "preparation":
				preparation.digest = versionOf("wrong")
			case "missing-boundary":
				r.serialize = nil
			case "uncalled-boundary":
				r.serialize = func(func() error) error { return nil }
			case "swallowed-error":
				r.serialize = func(run func() error) error { _ = run(); return nil }
				current = versionOf("wrong")
			case "hardlink":
				if err := os.Link(target, filepath.Join(f.sourceDir, "alias")); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				outside := filepath.Join(t.TempDir(), "work")
				if err := os.WriteFile(outside, []byte("current"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, target); err != nil {
					t.Fatal(err)
				}
			case "stale":
				if err := os.WriteFile(target, []byte("later work"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			sourceBefore, stateBefore := putBackStateBytes(t, f.sourceDir), putBackStateBytes(t, f.stateDir)
			result, err := r.restore(f.source, preparation, original, scope, w, current)
			wantStatus := putBackRestoreRefused
			if kind == "hardlink" {
				wantStatus = putBackRestoreRecoveryRequired
			}
			if err == nil || result.Status != wantStatus || result.Mutated || result.RetentionLinked {
				t.Fatalf("unsafe restoration: %+v, %v", result, err)
			}
			if !reflect.DeepEqual(sourceBefore, putBackStateBytes(t, f.sourceDir)) || !reflect.DeepEqual(stateBefore, putBackStateBytes(t, f.stateDir)) {
				t.Fatal("early refusal changed source/recovery evidence")
			}
		})
	}
}

func TestPutBackRestoreMutationBoundaryChangesRefuse(t *testing.T) {
	for _, kind := range []string{"bytes", "leaf-identity", "parent-identity", "new-entry", "mode", "acl", "ownership", "manifest", "attempt-entry", "attempt-swap", "snapshot", "staged-bytes", "staged-mode"} {
		t.Run(kind, func(t *testing.T) {
			f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
			ref := f.prepare(t)
			r := putBackTestRestorer(f)
			var sourceAfterInjection map[string][]byte
			var external string
			r.hook = func(at string) error {
				if at != "before-mutation" {
					return nil
				}
				target := filepath.Join(f.sourceDir, f.w.path)
				attempts, err := os.ReadDir(filepath.Join(f.stateDir, putBackRestoreDirectory))
				if err != nil || len(attempts) != 1 {
					t.Fatal("missing attempt")
				}
				attempt := filepath.Join(f.stateDir, putBackRestoreDirectory, attempts[0].Name())
				switch kind {
				case "bytes":
					err = os.WriteFile(target, []byte("new descriptor work"), 0o600)
				case "leaf-identity":
					external = filepath.Join(t.TempDir(), "retained-current")
					err = os.Rename(target, external)
					if err == nil {
						err = os.WriteFile(target, []byte("current"), 0o600)
					}
				case "parent-identity":
					external = filepath.Join(t.TempDir(), "retained-parent")
					err = os.Rename(filepath.Join(f.sourceDir, "notes"), external)
					if err == nil {
						err = os.Mkdir(filepath.Join(f.sourceDir, "notes"), 0o700)
					}
					if err == nil {
						err = os.WriteFile(target, []byte("current"), 0o600)
					}
				case "new-entry":
					err = os.WriteFile(filepath.Join(f.sourceDir, "notes/NEW_WORK"), []byte("retain"), 0o600)
				case "mode":
					err = os.Chmod(target, 0o640)
				case "acl":
					err = unix.Setxattr(target, xattrACL, aclFor(4), 0)
				case "ownership":
					r.preparations.ownershipCheck = func(*os.File, bool) bool { return false }
				case "manifest":
					err = os.WriteFile(filepath.Join(attempt, "manifest"), []byte("unknown binding"), 0o600)
				case "attempt-entry":
					err = os.WriteFile(filepath.Join(attempt, "UNKNOWN_WORK"), []byte("retain"), 0o600)
				case "attempt-swap":
					err = os.Rename(attempt, attempt+"-retained")
					if err == nil {
						err = os.Mkdir(attempt, 0o700)
					}
				case "snapshot":
					err = os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, f.original.binding.name()), []byte("changed evidence"), 0o600)
				case "staged-bytes":
					err = os.WriteFile(filepath.Join(attempt, "original"), []byte("unknown bytes"), 0o600)
				case "staged-mode":
					err = os.Chmod(filepath.Join(attempt, "original"), 0o644)
				}
				if errors.Is(err, unix.ENOTSUP) {
					t.Skip("filesystem does not support ACLs")
				}
				if err != nil {
					t.Fatal(err)
				}
				sourceAfterInjection = putBackStateBytes(t, f.sourceDir)
				return nil
			}
			result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
			if sourceAfterInjection == nil || err == nil || result.Status != putBackRestoreRecoveryRequired || !result.RetentionLinked || result.Mutated {
				t.Fatalf("changed mutation boundary accepted: %+v, %v", result, err)
			}
			if !reflect.DeepEqual(sourceAfterInjection, putBackStateBytes(t, f.sourceDir)) {
				t.Fatal("refusal changed source after injection")
			}
			if external != "" {
				if _, err := os.Stat(external); err != nil {
					t.Fatal("displaced external work lost")
				}
			}
		})
	}
}

func TestPutBackRestoreOpenDescriptorWritesRemainRecoverable(t *testing.T) {
	f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
	ref := f.prepare(t)
	writer, err := os.OpenFile(filepath.Join(f.sourceDir, f.w.path), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	r := putBackTestRestorer(f)
	r.hook = func(at string) error {
		if at == "mutated" {
			if err := writer.Truncate(0); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.WriteAt([]byte("LATE_DESCRIPTOR_WORK"), 0); err != nil {
				t.Fatal(err)
			}
			if err := writer.Sync(); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	stateBefore := putBackStateBytes(t, f.stateDir)
	result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if err == nil || !result.Mutated || result.Status != putBackRestoreUncertain {
		t.Fatalf("descriptor race certified: %+v, %v", result, err)
	}
	if raw, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path)); err != nil || string(raw) != "original" {
		t.Fatal("descriptor write corrupted restored inode")
	}
	if raw, err := os.ReadFile(filepath.Join(f.stateDir, putBackRestoreDirectory, result.Attempt, "retained-displaced")); err != nil || string(raw) != "LATE_DESCRIPTOR_WORK" {
		t.Fatal("late descriptor work lost")
	}
	assertPutBackRestoreEvidence(t, f, ref, stateBefore)
}

func TestPutBackRestoreFinalNameRaceRetainsUnknownInode(t *testing.T) {
	for _, beforeAbsent := range []bool{false, true} {
		f := newPutBackRestoreFixture(t, []byte("original"), beforeAbsent, []byte("current"), false)
		ref := f.prepare(t)
		r := putBackTestRestorer(f)
		r.renameFn = func(oldfd int, old string, newfd int, name string, flags uint) error {
			path := filepath.Join(f.sourceDir, f.w.path)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("UNKNOWN_FINAL_WORK"), 0o600); err != nil {
				t.Fatal(err)
			}
			return unix.Renameat2(oldfd, old, newfd, name, flags)
		}
		stateBefore := putBackStateBytes(t, f.stateDir)
		result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
		if err == nil || result.Status != putBackRestoreUncertain || !result.Mutated {
			t.Fatalf("unknown exchange certified: %+v, %v", result, err)
		}
		name := "original"
		if beforeAbsent {
			name = "displaced"
		}
		if raw, err := os.ReadFile(filepath.Join(f.stateDir, putBackRestoreDirectory, result.Attempt, name)); err != nil || string(raw) != "UNKNOWN_FINAL_WORK" {
			t.Fatal("unknown inode discarded")
		}
		if raw, err := os.ReadFile(filepath.Join(f.stateDir, putBackRestoreDirectory, result.Attempt, "retained-displaced")); err != nil || string(raw) != "current" {
			t.Fatal("pinned displaced work lost")
		}
		assertPutBackRestoreEvidence(t, f, ref, stateBefore)
	}
}

func TestPutBackRestoreAbsentTargetNeverOverwritesNewWork(t *testing.T) {
	f := newPutBackRestoreFixture(t, []byte("original"), false, nil, true)
	ref := f.prepare(t)
	r := putBackTestRestorer(f)
	r.renameFn = func(oldfd int, old string, newfd int, name string, flags uint) error {
		path := filepath.Join(f.sourceDir, f.w.path)
		if err := os.WriteFile(path, []byte("NEW_UNRELATED_WORK"), 0o600); err != nil {
			t.Fatal(err)
		}
		return unix.Renameat2(oldfd, old, newfd, name, flags)
	}
	stateBefore := putBackStateBytes(t, f.stateDir)
	result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if err == nil || result.Mutated || result.Status != putBackRestoreUncertain {
		t.Fatalf("new work overwritten: %+v, %v", result, err)
	}
	if raw, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path)); err != nil || string(raw) != "NEW_UNRELATED_WORK" {
		t.Fatal("new work lost")
	}
	assertPutBackRestoreEvidence(t, f, ref, stateBefore)
}

func TestPutBackRestoreAmbiguousRenameErrorRetainsEvidence(t *testing.T) {
	f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
	ref := f.prepare(t)
	r := putBackTestRestorer(f)
	r.renameFn = func(oldfd int, old string, newfd int, name string, flags uint) error {
		if err := unix.Renameat2(oldfd, old, newfd, name, flags); err != nil {
			t.Fatal(err)
		}
		return unix.EIO // A lost/error response cannot prove non-execution.
	}
	stateBefore := putBackStateBytes(t, f.stateDir)
	result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
	if err == nil || result.Status != putBackRestoreUncertain {
		t.Fatalf("ambiguous rename claimed no mutation: %+v, %v", result, err)
	}
	if raw, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path)); err != nil || string(raw) != "original" {
		t.Fatal("test did not exercise an applied mutation")
	}
	if raw, err := os.ReadFile(filepath.Join(f.stateDir, putBackRestoreDirectory, result.Attempt, "retained-displaced")); err != nil || string(raw) != "current" {
		t.Fatal("ambiguous outcome lost displaced inode")
	}
	assertPutBackRestoreEvidence(t, f, ref, stateBefore)
}

func TestPutBackRestoreUnsupportedExchangeAndSyncRefuse(t *testing.T) {
	for _, kind := range []string{"exchange", "retention", "cross-device", "sync-before", "sync-after", "hook-after"} {
		f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
		ref := f.prepare(t)
		r := putBackTestRestorer(f)
		sourceBefore, stateBefore := putBackStateBytes(t, f.sourceDir), putBackStateBytes(t, f.stateDir)
		after := false
		r.hook = func(at string) error {
			if kind == "retention" && at == "original-synced" {
				// Unexpected additional aliases make private inode accounting unprovable.
				return os.Link(filepath.Join(f.sourceDir, f.w.path), filepath.Join(f.sourceDir, "external-alias"))
			}
			if at == "mutated" {
				after = true
				if kind == "hook-after" {
					return errors.New("interrupted")
				}
			}
			return nil
		}
		if kind == "exchange" {
			r.renameFn = func(int, string, int, string, uint) error { return unix.ENOSYS }
		}
		if kind == "cross-device" {
			r.linkFn = func(int, string, int, string, int) error { return unix.EXDEV }
		}
		if kind == "sync-before" {
			r.syncFn = func(*os.File) error { return unix.EIO }
		}
		if kind == "sync-after" {
			r.syncFn = func(f *os.File) error {
				if after {
					return unix.EIO
				}
				return f.Sync()
			}
		}
		result, err := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
		if err == nil || result.Status == putBackRestoreRestored {
			t.Fatalf("unsupported guarantee accepted: %+v", result)
		}
		if !result.Mutated && kind != "retention" && !reflect.DeepEqual(sourceBefore, putBackStateBytes(t, f.sourceDir)) {
			t.Fatal("pre-mutation refusal changed source")
		}
		assertPutBackRestoreEvidence(t, f, ref, stateBefore)
	}
}

func TestPutBackRestorePreservesACLAndSerializes(t *testing.T) {
	f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
	ref := f.prepare(t)
	path := filepath.Join(f.sourceDir, f.w.path)
	if err := unix.Setxattr(path, xattrACL, aclFor(4), 0); errors.Is(err, unix.ENOTSUP) {
		t.Skip("no ACL support")
	} else if err != nil {
		t.Fatal(err)
	}
	before, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := accessOf(before)
	before.Close()
	if err != nil {
		t.Fatal(err)
	}
	r := putBackTestRestorer(f)
	var mu sync.Mutex
	r.serialize = func(run func() error) error { mu.Lock(); defer mu.Unlock(); return run() }
	var wg sync.WaitGroup
	results := make(chan putBackRestoreResult, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, _ := r.restore(f.source, ref, f.original, "scope", f.w, f.current)
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	succeeded := 0
	for result := range results {
		if result.Status == putBackRestoreRestored {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatalf("exact current binding restored %d times", succeeded)
	}
	after, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	got, err := accessOf(after)
	if err != nil || got != want {
		t.Fatal("restore changed current ownership, mode or ACL")
	}
}

func TestPutBackRestoreCrashBoundaries(t *testing.T) {
	for _, boundary := range []string{"validated", "attempt-created", "manifest-synced", "original-synced", "displaced-linked", "displaced-retained", "before-mutation", "mutated", "namespace-synced", "verified"} {
		t.Run(boundary, func(t *testing.T) {
			f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("current"), false)
			ref := f.prepare(t)
			stateBefore := putBackStateBytes(t, f.stateDir)
			cmd := crashHelperCommand(restoreCrashRole)
			cmd.Env = append(cmd.Env, "HATAORI_RESTORE_TEST_CRASH="+boundary, "HATAORI_RESTORE_TEST_SOURCE="+f.sourceDir, "HATAORI_RESTORE_TEST_STATE="+f.stateDir)
			err := cmd.Run()
			var exit *osexec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("crash boundary not reached: %v", err)
			}
			assertPutBackRestoreEvidence(t, f, ref, stateBefore)
			raw, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path))
			if err != nil || string(raw) != "original" && string(raw) != "current" {
				t.Fatal("crash lost live versions")
			}
			if string(raw) == "original" {
				found := false
				for path, content := range putBackStateBytes(t, filepath.Join(f.stateDir, putBackRestoreDirectory)) {
					if strings.HasSuffix(path, "/retained-displaced") && string(content) == "current" {
						found = true
					}
				}
				if !found {
					t.Fatal("crash removed public name before privately retaining inode")
				}
			}
		})
	}
}

func init() {
	crashHelpers[restoreCrashRole] = runRestoreCrashHelper
}

func runRestoreCrashHelper() {
	boundary := os.Getenv("HATAORI_RESTORE_TEST_CRASH")
	state, err := os.OpenRoot(os.Getenv("HATAORI_RESTORE_TEST_STATE"))
	if err != nil {
		crashHelperFatal(err)
	}
	defer state.Close()
	source, err := os.OpenRoot(os.Getenv("HATAORI_RESTORE_TEST_SOURCE"))
	if err != nil {
		crashHelperFatal(err)
	}
	defer source.Close()
	holdCrashHelper()
	snapshots := &fileSnapshots{state: state}
	dir, err := snapshots.open(false)
	if err != nil {
		crashHelperFatal(err)
	}
	defer dir.Close()
	names, err := dir.ReadDir(-1)
	if err != nil {
		crashHelperFatal(err)
	}
	for _, name := range names {
		if !strings.HasSuffix(name.Name(), ".put-back") {
			continue
		}
		raw, err := snapshotReadFile(dir, name.Name(), true)
		if err != nil {
			crashHelperFatal(err)
		}
		var record putBackRecord
		if json.Unmarshal(raw, &record) != nil {
			crashHelperFatal("bad record")
		}
		ref, err := verifyPutBack(raw, record.Binding)
		if err != nil {
			crashHelperFatal(err)
		}
		r := &putBackRestore{preparations: &putBackPreparations{snapshots: snapshots}, serialize: func(run func() error) error { return run() }, hook: func(at string) error {
			if at == boundary {
				os.Exit(73)
			}
			return nil
		}}
		original := snapshotRef{record.Binding.Original, record.Binding.OriginalDigest}
		_, err = r.restore(source, ref, original, record.Binding.Original.Scope, placing{path: record.Binding.Original.Path, was: record.Binding.Original.Version}, record.Binding.Current)
		crashHelperFatalf("expected crash did not occur: %v", err)
	}
	crashHelperFatal("missing preparation")
}
