package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

type snapshotFixture struct {
	snapshots *fileSnapshots
	source    *os.Root
	stateDir  string
	sourceDir string
	sentinel  string
}

func newSnapshotFixture(t *testing.T) snapshotFixture {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("snapshot preparation refuses platforms without an effective ACL reader")
	}
	return newSnapshotRoots(t)
}

func newSnapshotRoots(t *testing.T) snapshotFixture {
	t.Helper()
	base := t.TempDir()
	stateDir, sourceDir := filepath.Join(base, "state"), filepath.Join(base, "source")
	for _, dir := range []string{stateDir, sourceDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sentinel := filepath.Join(base, "unrelated")
	if err := os.WriteFile(sentinel, []byte("unrelated work\x00\xff"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := os.OpenRoot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		state.Close()
		source.Close()
		got, err := os.ReadFile(sentinel)
		if err != nil || string(got) != "unrelated work\x00\xff" {
			t.Errorf("unrelated sentinel changed: %q, %v", got, err)
		}
	})
	return snapshotFixture{&fileSnapshots{state: state}, source, stateDir, sourceDir, sentinel}
}

func (f snapshotFixture) put(t *testing.T, path string, content []byte) placing {
	t.Helper()
	full := filepath.Join(f.sourceDir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return placing{path: path, was: versionOf(string(content))}
}

func TestFileSnapshotsOriginal(t *testing.T) {
	for _, content := range [][]byte{nil, []byte("original\x00\xff\r\n"), bytes.Repeat([]byte{'x'}, FileMax)} {
		t.Run(versionOf(string(content))[:8], func(t *testing.T) {
			f := newSnapshotFixture(t)
			w := f.put(t, "notes/original", content)
			ref, err := f.snapshots.prepare(f.source, "scope-a", w)
			if err != nil {
				t.Fatal(err)
			}
			f.put(t, w.path, []byte("changed after preparation"))
			state, err := os.OpenRoot(f.stateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			reopened := &fileSnapshots{state: state}
			repeated, err := reopened.prepare(f.source, "scope-a", w)
			if err != nil || repeated != ref {
				t.Fatalf("original reference changed: %v", err)
			}
			got, absent, err := reopened.read(ref, "scope-a", w)
			if err != nil || absent || !bytes.Equal(got, content) {
				t.Fatalf("not exact original bytes: absent=%v err=%v", absent, err)
			}
			if got, err := os.ReadFile(filepath.Join(f.sourceDir, w.path)); err != nil || string(got) != "changed after preparation" {
				t.Fatalf("helper changed source: %v", err)
			}
		})
	}
}

func TestFileSnapshotsAbsent(t *testing.T) {
	f := newSnapshotFixture(t)
	w := placing{path: "missing/parents/file"}
	ref, err := f.snapshots.prepare(f.source, "scope", w)
	if err != nil {
		t.Fatal(err)
	}
	if got, absent, err := f.snapshots.read(ref, "scope", w); err != nil || !absent || len(got) != 0 {
		t.Fatalf("absence lost: %q %v %v", got, absent, err)
	}
	if _, err := os.Stat(filepath.Join(f.sourceDir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preparation created source parents")
	}
	f.put(t, w.path, []byte("later"))
	if again, err := f.snapshots.prepare(f.source, "scope", w); err != nil || again != ref {
		t.Fatalf("absence overwritten: %v", err)
	}
}

func TestFileSnapshotsBinding(t *testing.T) {
	f := newSnapshotFixture(t)
	w := f.put(t, "note", []byte("original"))
	ref, err := f.snapshots.prepare(f.source, "scope", w)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []snapshotBinding{
		{"other", w.path, w.was}, {"scope", "other", w.was}, {"scope", w.path, versionOf("other")}, {"scope", w.path, ""},
	} {
		if _, _, err := f.snapshots.read(ref, b.Scope, placing{path: b.Path, was: b.Version}); err == nil {
			t.Fatal("reference accepted for another binding")
		}
		// Copy a valid envelope to another binding's slot and forge that binding
		// on the reference. The stored binding must independently refuse it.
		raw, err := os.ReadFile(filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		forged := snapshotRef{b, ref.digest}
		if _, _, err := f.snapshots.read(forged, b.Scope, placing{path: b.Path, was: b.Version}); err == nil {
			t.Fatal("stored binding guard accepted a copied envelope")
		}
		if _, err := f.snapshots.prepare(f.source, b.Scope, placing{path: b.Path, was: b.Version}); err == nil {
			t.Fatal("preparation accepted a copied envelope")
		}
	}
}

func TestFileSnapshotsRefusals(t *testing.T) {
	for _, kind := range []string{"hash", "expected-absence", "expected-present", "escape", "absolute", "dot", "empty-scope", "invalid-utf8-scope", "version", "source-link", "parent-link", "source-directory", "oversize", "state-link", "state-public", "snapshot-public", "published-link", "corrupt", "digest", "absent-content"} {
		t.Run(kind, func(t *testing.T) {
			f := newSnapshotFixture(t)
			w := f.put(t, "note", []byte("original"))
			scope := "scope"
			switch kind {
			case "hash":
				w.was = versionOf("wrong")
			case "expected-absence":
				w.was = ""
			case "expected-present":
				w.path = "missing"
			case "escape":
				w.path = "../unrelated"
			case "absolute":
				w.path = f.sentinel
			case "dot":
				w.path = "./note"
			case "empty-scope":
				scope = ""
			case "invalid-utf8-scope":
				scope = "scope\xff"
			case "version":
				w.was = "NOT-A-HASH"
			case "source-link":
				mustSnapshotLink(t, f.sentinel, filepath.Join(f.sourceDir, "link"))
				w.path = "link"
			case "parent-link":
				mustSnapshotLink(t, f.sourceDir, filepath.Join(f.sourceDir, "link"))
				w.path = "link/note"
			case "source-directory":
				if err := os.Mkdir(filepath.Join(f.sourceDir, "dir"), 0o700); err != nil {
					t.Fatal(err)
				}
				w.path = "dir"
			case "oversize":
				w = f.put(t, "large", bytes.Repeat([]byte{'x'}, FileMax+1))
			case "state-link":
				mustSnapshotLink(t, f.sourceDir, filepath.Join(f.stateDir, snapshotDirectory))
			case "state-public":
				if err := os.Chmod(f.stateDir, 0o755); err != nil {
					t.Fatal(err)
				}
			case "snapshot-public":
				dir := filepath.Join(f.stateDir, snapshotDirectory)
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			case "published-link":
				if err := os.Mkdir(filepath.Join(f.stateDir, snapshotDirectory), 0o700); err != nil {
					t.Fatal(err)
				}
				b := snapshotBinding{scope, w.path, w.was}
				mustSnapshotLink(t, f.sentinel, filepath.Join(f.stateDir, snapshotDirectory, b.name()))
			case "corrupt", "digest", "absent-content":
				if kind == "absent-content" {
					w = placing{path: "missing"}
				}
				ref, err := f.snapshots.prepare(f.source, scope, w)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "digest" {
					ref.digest = versionOf("wrong")
				} else {
					e := snapshotEnvelope{ref.binding, kind == "absent-content", []byte("wrong")}
					raw, _ := json.Marshal(e)
					if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name()), raw, 0o600); err != nil {
						t.Fatal(err)
					}
					// Even recomputing the envelope digest cannot bypass content verification.
					ref.digest = versionOf(string(raw))
				}
				if _, _, err := f.snapshots.read(ref, scope, w); err == nil {
					t.Fatal("read accepted corrupt snapshot")
				}
				if kind == "digest" {
					return
				}
			}
			if ref, err := f.snapshots.prepare(f.source, scope, w); err == nil || ref != (snapshotRef{}) {
				t.Fatalf("refusal published a usable reference: %v", err)
			} else if err.Error() != string(errSnapshot) {
				t.Fatalf("error exposed input: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(f.sourceDir, "note")); err != nil || string(got) != "original" {
				t.Fatalf("refusal changed source: %v", err)
			}
		})
	}
}

func mustSnapshotLink(t *testing.T, old, new string) {
	t.Helper()
	if err := os.Symlink(old, new); err != nil {
		t.Fatal(err)
	}
}

var snapshotBoundaries = []string{"directory-synced", "source-read", "temp-created", "temp-partial", "temp-written", "temp-synced", "published", "publication-synced", "verified"}

func runSnapshotCrashHelper() {
	step := os.Getenv("HATAORI_SNAPSHOT_CRASH_STEP")
	state, err := os.OpenRoot(os.Getenv("HATAORI_SNAPSHOT_STATE"))
	if err != nil {
		crashHelperFatal(err)
	}
	source, err := os.OpenRoot(os.Getenv("HATAORI_SNAPSHOT_SOURCE"))
	if err != nil {
		crashHelperFatal(err)
	}
	holdCrashHelper()
	s := &fileSnapshots{state: state, hook: func(at string) error {
		if at == step {
			os.Exit(73) // No defers or orderly cleanup: abandon the preparation.
		}
		return nil
	}}
	w := placing{path: "note", was: versionOf("original\x00\xff")}
	if os.Getenv("HATAORI_SNAPSHOT_ABSENT") == "1" {
		w.was = ""
	}
	_, err = s.prepare(source, "scope", w)
	crashHelperFatalf("crash boundary not reached: %v", err)
}

func TestFileSnapshotsCrash(t *testing.T) {
	for _, absent := range []bool{false, true} {
		for _, step := range snapshotBoundaries {
			name := step
			if absent {
				name += "-absent"
			}
			t.Run(name, func(t *testing.T) {
				f := newSnapshotFixture(t)
				w := placing{path: "note"}
				if !absent {
					w = f.put(t, w.path, []byte("original\x00\xff"))
				}
				cmd := crashHelperCommand(snapshotCrashRole)
				cmd.Env = append(cmd.Env, "HATAORI_SNAPSHOT_CRASH_STEP="+step, "HATAORI_SNAPSHOT_STATE="+f.stateDir, "HATAORI_SNAPSHOT_SOURCE="+f.sourceDir)
				if absent {
					cmd.Env = append(cmd.Env, "HATAORI_SNAPSHOT_ABSENT=1")
				}
				out, err := cmd.CombinedOutput()
				var exited *osexec.ExitError
				if !errors.As(err, &exited) || exited.ExitCode() != 73 {
					t.Fatalf("not an injected crash: %v %s", err, out)
				}
				b := snapshotBinding{"scope", w.path, w.was}
				raw, err := os.ReadFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()))
				published := step == "published" || step == "publication-synced" || step == "verified"
				if !published {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("atomic publication exposed an unfinished reference at %s: %v", step, err)
					}
				} else if err != nil {
					t.Fatal(err)
				} else if _, err := snapshotVerify(raw, b); err != nil {
					t.Fatalf("published snapshot incomplete: %v", err)
				}
				ref, err := f.snapshots.prepare(f.source, "scope", w)
				if err != nil {
					t.Fatalf("cannot prepare after reopen: %v", err)
				}
				got, gotAbsent, err := f.snapshots.read(ref, "scope", w)
				if err != nil || gotAbsent != absent || !absent && string(got) != "original\x00\xff" {
					t.Fatalf("crash lost original: %q %v %v", got, gotAbsent, err)
				}
			})
		}
	}
}

func TestFileSnapshotsFailedBoundary(t *testing.T) {
	for _, step := range snapshotBoundaries {
		t.Run(step, func(t *testing.T) {
			f := newSnapshotFixture(t)
			w := f.put(t, "note", []byte("original"))
			f.snapshots.hook = func(at string) error {
				if at == step {
					return errors.New("interrupted")
				}
				return nil
			}
			if ref, err := f.snapshots.prepare(f.source, "scope", w); err == nil || ref != (snapshotRef{}) {
				t.Fatal("failed preparation returned a reference")
			}
		})
	}
}

func TestFileSnapshotsConcurrent(t *testing.T) {
	f := newSnapshotFixture(t)
	w := f.put(t, "note", []byte("original"))
	const count = 8
	var refs [count]snapshotRef
	var errs [count]error
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() { refs[i], errs[i] = f.snapshots.prepare(f.source, "scope", w) })
	}
	wg.Wait()
	for i := range count {
		if errs[i] != nil || refs[i] != refs[0] {
			t.Fatalf("concurrent preparation %d: %v", i, errs[i])
		}
	}
	entries, err := os.ReadDir(filepath.Join(f.stateDir, snapshotDirectory))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.Mode().Perm()&0o077 != 0 || !info.Mode().IsRegular() {
			t.Fatalf("snapshot is not private: %v", err)
		}
		if !strings.HasPrefix(entry.Name(), ".preparing-") && entry.Name() != refs[0].binding.name() {
			t.Fatal("unexpected snapshot name")
		}
	}
}

// This runs on every target, including Darwin: unsupported ACL verification is
// an exercised refusal, never a silently successful privacy check.
func TestFileSnapshotsPrivacyPlatform(t *testing.T) {
	f := newSnapshotRoots(t)
	w := f.put(t, "note", []byte("original"))
	ref, err := f.snapshots.prepare(f.source, "scope", w)
	if runtime.GOOS == "linux" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || ref != (snapshotRef{}) {
		t.Fatal("unverified ACL privacy accepted")
	}
	if _, err := os.Lstat(filepath.Join(f.stateDir, snapshotDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unsupported platform created snapshot storage")
	}
	if got, err := os.ReadFile(filepath.Join(f.sourceDir, w.path)); err != nil || string(got) != "original" {
		t.Fatal("refusal changed source")
	}
}

func TestFileSnapshotsEmptyEncoding(t *testing.T) {
	for _, absent := range []bool{false, true} {
		b := snapshotBinding{"scope", "empty", versionOf("")}
		content := []byte(nil) // Not the encoding produced for an existing empty file.
		if absent {
			b.Version = ""
			content = []byte{} // Not the encoding produced for absence.
		}
		raw, err := json.Marshal(snapshotEnvelope{b, absent, content})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := snapshotVerify(raw, b); err == nil {
			t.Fatalf("noncanonical empty content accepted: absent=%v", absent)
		}
	}
}

func TestFileSnapshotsInvalidScopeNeverPublishes(t *testing.T) {
	f := newSnapshotFixture(t)
	w := f.put(t, "note", []byte("original"))
	if _, err := f.snapshots.prepare(f.source, "scope\xff", w); err == nil {
		t.Fatal("invalid scope accepted")
	}
	// Invalid bindings must be rejected before any storage is created, not
	// merely return an error after publication. This avoids depending on the
	// JSON encoder's spelling of invalid bytes versus a valid replacement rune.
	if _, err := os.Lstat(filepath.Join(f.stateDir, snapshotDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid scope created snapshot storage")
	}
	b := snapshotBinding{"scope\ufffd", w.path, w.was}
	if _, err := f.snapshots.prepare(f.source, b.Scope, w); err != nil {
		t.Fatal(err)
	}
}

func TestFileSnapshotsCompetingPublication(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		f := newSnapshotFixture(t)
		w := f.put(t, "note", []byte("original"))
		b := snapshotBinding{"scope", w.path, w.was}
		var other []byte
		f.snapshots.hook = func(step string) error {
			if step != "temp-synced" {
				return nil
			}
			e := snapshotEnvelope{b, false, []byte("original")}
			if corrupt {
				e.Content = []byte("unrelated existing work")
			}
			other, _ = json.Marshal(e)
			return os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()), other, 0o600)
		}
		ref, err := f.snapshots.prepare(f.source, "scope", w)
		if corrupt {
			if err == nil || ref != (snapshotRef{}) {
				t.Fatal("competing corrupt publication accepted")
			}
		} else if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()))
		if err != nil || !bytes.Equal(got, other) {
			t.Fatal("existing publication overwritten")
		}
	}
}

func TestFileSnapshotsReadPrivacyPlatform(t *testing.T) {
	f := newSnapshotRoots(t)
	w := placing{path: "note", was: versionOf("original")}
	b := snapshotBinding{"scope", w.path, w.was}
	raw, err := json.Marshal(snapshotEnvelope{b, false, []byte("original")})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.stateDir, snapshotDirectory)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, b.name()), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, absent, err := f.snapshots.read(snapshotRef{b, versionOf(string(raw))}, b.Scope, w)
	if runtime.GOOS == "linux" {
		if err != nil || absent || string(got) != "original" {
			t.Fatalf("valid private snapshot refused: %v", err)
		}
	} else if err == nil || got != nil || absent {
		t.Fatal("unsupported platform read a valid stored snapshot")
	}
}
