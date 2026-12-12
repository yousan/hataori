package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

type putBackFixture struct {
	snapshotFixture
	preparations *putBackPreparations
	original     snapshotRef
	w            placing
	current      string
}

func newPutBackFixture(t *testing.T, originalAbsent, currentAbsent bool) putBackFixture {
	t.Helper()
	f := newSnapshotFixture(t)
	w := placing{path: "notes/held"}
	if !originalAbsent {
		w = f.put(t, w.path, []byte("original\x00\xff\r\n"))
	}
	original, err := f.snapshots.prepare(f.source, "scope", w)
	if err != nil {
		t.Fatal(err)
	}
	current := ""
	if currentAbsent {
		if !originalAbsent {
			if err := os.Remove(filepath.Join(f.sourceDir, w.path)); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		current = f.put(t, w.path, []byte("displaced\x00\xfe\n")).was
	}
	f.put(t, "notes/untracked", []byte("unrelated untracked content"))
	t.Cleanup(func() {
		raw, err := os.ReadFile(filepath.Join(f.sourceDir, "notes/untracked"))
		if err != nil || string(raw) != "unrelated untracked content" {
			t.Error("unrelated source sentinel changed")
		}
	})
	return putBackFixture{f, &putBackPreparations{snapshots: f.snapshots}, original, w, current}
}

func (f putBackFixture) prepare(t *testing.T) putBackRef {
	t.Helper()
	ref, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func assertPutBackContents(t *testing.T, f putBackFixture, ref putBackRef, originalAbsent, currentAbsent bool) {
	t.Helper()
	got, err := f.preparations.read(ref, f.original, "scope", f.w, f.current)
	if err != nil || got.OriginalAbsent != originalAbsent || got.DisplacedAbsent != currentAbsent ||
		!originalAbsent && string(got.Original) != "original\x00\xff\r\n" || !currentAbsent && string(got.Displaced) != "displaced\x00\xfe\n" {
		t.Fatalf("retained versions changed: %+v %v", got, err)
	}
	if !putBackCurrent(f.source, f.w.path, f.current) {
		t.Fatal("preparation changed source")
	}
}

func TestPutBackPreparationRetainsExactVersions(t *testing.T) {
	for _, originalAbsent := range []bool{false, true} {
		for _, currentAbsent := range []bool{false, true} {
			f := newPutBackFixture(t, originalAbsent, currentAbsent)
			ref := f.prepare(t)
			assertPutBackContents(t, f, ref, originalAbsent, currentAbsent)
			state, err := os.OpenRoot(f.stateDir)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			f.preparations = &putBackPreparations{snapshots: &fileSnapshots{state: state}}
			if repeated := f.prepare(t); repeated != ref {
				t.Fatal("reopen changed operation identity")
			}
			assertPutBackContents(t, f, ref, originalAbsent, currentAbsent)
			// Recovery retains both versions after a later live edit. Preparing
			// the stale operation again must refuse rather than recapture it.
			f.put(t, f.w.path, []byte("later live edit"))
			if got, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current); err == nil || got != (putBackRef{}) {
				t.Fatal("stale repeat accepted")
			}
			retained, err := f.preparations.read(ref, f.original, "scope", f.w, f.current)
			if err != nil || retained.DisplacedAbsent != currentAbsent || !currentAbsent && string(retained.Displaced) != "displaced\x00\xfe\n" {
				t.Fatal("later edit recaptured displaced bytes")
			}
			if raw, _ := os.ReadFile(filepath.Join(f.sourceDir, f.w.path)); string(raw) != "later live edit" {
				t.Fatal("later edit overwritten")
			}
		}
	}
}

func TestPutBackPreparationRefusals(t *testing.T) {
	for _, kind := range []string{"stale", "scope", "path", "version", "digest", "original-corrupt", "prepared-original-corrupt", "displaced-corrupt", "record-corrupt", "record-public", "record-link", "original-link", "source-link", "parent-link", "state-public", "escape", "absolute", "closed-source"} {
		t.Run(kind, func(t *testing.T) {
			f := newPutBackFixture(t, false, false)
			scope, w, current, original := "scope", f.w, f.current, f.original
			var prepared putBackRef
			if kind == "prepared-original-corrupt" || kind == "displaced-corrupt" || kind == "record-corrupt" || kind == "record-public" || kind == "record-link" {
				prepared = f.prepare(t)
			}
			snapshotPath := filepath.Join(f.stateDir, snapshotDirectory, original.binding.name())
			recordPath := filepath.Join(f.stateDir, snapshotDirectory, prepared.binding.name())
			switch kind {
			case "stale":
				current = versionOf("stale")
			case "scope":
				scope = "other"
			case "path":
				w.path = "notes/other"
			case "version":
				w.was = versionOf("wrong original")
			case "digest":
				original.digest = versionOf("wrong envelope")
			case "original-corrupt", "prepared-original-corrupt":
				if err := os.WriteFile(snapshotPath, []byte("corrupt original"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "displaced-corrupt":
				b := snapshotBinding{"scope", w.path, current}
				if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()), []byte("corrupt displaced"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "record-corrupt":
				if err := os.WriteFile(recordPath, []byte("partial record"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "record-public":
				if err := os.Chmod(recordPath, 0o644); err != nil {
					t.Fatal(err)
				}
			case "record-link", "original-link":
				target := recordPath
				if kind == "original-link" {
					target = snapshotPath
				}
				raw, err := os.ReadFile(target)
				if err != nil {
					t.Fatal(err)
				}
				outside := filepath.Join(t.TempDir(), "valid-external-object")
				if err := os.WriteFile(outside, raw, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, target); err != nil {
					t.Fatal(err)
				}
			case "source-link":
				path := filepath.Join(f.sourceDir, w.path)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				outside := filepath.Join(t.TempDir(), "valid-displaced-content")
				if err := os.WriteFile(outside, raw, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, path); err != nil {
					t.Fatal(err)
				}
			case "parent-link":
				if err := os.Rename(filepath.Join(f.sourceDir, "notes"), filepath.Join(f.sourceDir, "moved")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("moved", filepath.Join(f.sourceDir, "notes")); err != nil {
					t.Fatal(err)
				}
			case "state-public":
				if err := os.Chmod(f.stateDir, 0o755); err != nil {
					t.Fatal(err)
				}
			case "escape":
				w.path = "../outside"
			case "absolute":
				w.path = "/outside"
			case "closed-source":
				f.source.Close()
			}
			// Preserve every pre-existing state object, including corrupt bytes.
			before := putBackStateBytes(t, f.stateDir)
			sourceBefore, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path))
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.preparations.prepare(f.source, original, scope, w, current)
			if err == nil || got != (putBackRef{}) {
				t.Fatal("unsafe preparation accepted")
			}
			after := putBackStateBytes(t, f.stateDir)
			if len(before) != len(after) {
				t.Fatal("refusal created unexpected private state")
			}
			sourceAfter, err := os.ReadFile(filepath.Join(f.sourceDir, f.w.path))
			if err != nil || !bytes.Equal(sourceBefore, sourceAfter) {
				t.Fatal("refusal changed held source")
			}
			for path, raw := range before {
				if !bytes.Equal(raw, after[path]) {
					t.Fatalf("pre-existing state overwritten: %s", path)
				}
			}
			if prepared != (putBackRef{}) {
				if _, err := f.preparations.read(prepared, original, scope, w, current); err == nil {
					t.Fatal("invalid prepared record accepted")
				}
			}
		})
	}
}

func TestPutBackPreparationSourceOwnershipRefusal(t *testing.T) {
	for _, node := range []string{"root", "parent", "file"} {
		f := newPutBackFixture(t, false, false)
		rootInfo, err := os.Stat(f.sourceDir)
		if err != nil {
			t.Fatal(err)
		}
		f.preparations.ownershipCheck = func(file *os.File, directory bool) bool {
			switch node {
			case "root":
				st, err := file.Stat()
				return err == nil && !os.SameFile(st, rootInfo)
			case "parent":
				return !directory || file.Name() != "notes"
			default:
				return directory
			}
		}
		before := putBackStateBytes(t, f.stateDir)
		if ref, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current); err == nil || ref != (putBackRef{}) {
			t.Fatalf("unverifiable %s ownership accepted", node)
		}
		after := putBackStateBytes(t, f.stateDir)
		if len(before) != len(after) {
			t.Fatal("ownership refusal published state")
		}
		for path, raw := range before {
			if !bytes.Equal(raw, after[path]) {
				t.Fatal("ownership refusal changed state")
			}
		}
		if !putBackCurrent(f.source, f.w.path, f.current) {
			t.Fatal("ownership refusal changed source")
		}
	}
}

func TestPutBackPreparationSourcePaths(t *testing.T) {
	f := newPutBackFixture(t, false, false)
	for _, path := range []string{"../unrelated", f.sentinel, "notes/untracked/child"} {
		for _, expected := range []string{"", versionOf("unrelated work\x00\xff")} {
			if putBackCurrent(f.source, path, expected) {
				t.Fatalf("unsafe source path accepted: %s", path)
			}
		}
	}
}

func putBackStateBytes(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	result := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			result[path] = raw
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPutBackPreparationBoundReadback(t *testing.T) {
	f := newPutBackFixture(t, false, false)
	ref := f.prepare(t)
	for _, kind := range []string{"scope", "path", "original-version", "current", "record-digest", "reference-binding", "original-digest", "copied-binding"} {
		scope, w, current, original, prepared := "scope", f.w, f.current, f.original, ref
		switch kind {
		case "scope":
			scope = "other"
		case "path":
			w.path = "notes/other"
		case "original-version":
			w.was = versionOf("other original")
		case "current":
			current = versionOf("other current")
		case "record-digest":
			prepared.digest = versionOf("forged digest")
		case "reference-binding":
			prepared.binding.Current = versionOf("forged current binding")
		case "original-digest":
			original.digest = versionOf("forged original digest")
		case "copied-binding":
			scope = "other"
			original.binding.Scope = scope
			prepared.binding.Original.Scope = scope
			raw, err := os.ReadFile(filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, prepared.binding.name()), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.preparations.read(prepared, original, scope, w, current); err == nil {
			t.Fatalf("%s read binding accepted", kind)
		}
	}
}

var putBackBoundaries = []string{"current-checked", "directory-synced", "displaced-prepared", "temp-created", "temp-partial", "temp-written", "temp-synced", "published", "publication-synced", "verified"}

func TestPutBackPreparationSyncRefusals(t *testing.T) {
	for failAt := 1; failAt <= 4; failAt++ {
		f := newPutBackFixture(t, false, false)
		calls := 0
		f.preparations.syncFn = func(file *os.File) error {
			calls++
			if calls == failAt {
				return errors.New("injected persistence failure")
			}
			return file.Sync()
		}
		if ref, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current); err == nil || ref != (putBackRef{}) {
			t.Fatalf("sync %d failure returned usable reference", failAt)
		}
		f.preparations.syncFn = nil
		assertPutBackContents(t, f, f.prepare(t), false, false)
	}
}

func TestPutBackPreparationLateSourceChange(t *testing.T) {
	f := newPutBackFixture(t, false, false)
	f.preparations.hook = func(at string) error {
		if at == "published" {
			f.put(t, f.w.path, []byte("concurrent edit"))
		}
		return nil
	}
	if ref, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current); err == nil || ref != (putBackRef{}) {
		t.Fatal("late stale content accepted")
	}
	if raw, _ := os.ReadFile(filepath.Join(f.sourceDir, f.w.path)); string(raw) != "concurrent edit" {
		t.Fatal("late edit overwritten")
	}
}

func runPreparationCrashHelper() {
	step := os.Getenv("HATAORI_PUT_BACK_CRASH")
	state, err := os.OpenRoot(os.Getenv("HATAORI_PUT_BACK_STATE"))
	if err != nil {
		crashHelperFatal(err)
	}
	source, err := os.OpenRoot(os.Getenv("HATAORI_PUT_BACK_SOURCE"))
	if err != nil {
		crashHelperFatal(err)
	}
	var original snapshotRef
	if err := json.Unmarshal([]byte(os.Getenv("HATAORI_PUT_BACK_ORIGINAL_BINDING")), &original.binding); err != nil {
		crashHelperFatal(err)
	}
	original.digest = os.Getenv("HATAORI_PUT_BACK_ORIGINAL_DIGEST")
	holdCrashHelper()
	p := &putBackPreparations{snapshots: &fileSnapshots{state: state}, hook: func(at string) error {
		if at == step {
			os.Exit(74)
		}
		return nil
	}}
	_, err = p.prepare(source, original, "scope", placing{path: original.binding.Path, was: original.binding.Version}, os.Getenv("HATAORI_PUT_BACK_CURRENT"))
	crashHelperFatalf("crash boundary not reached: %v", err)
}

func TestPutBackPreparationCrash(t *testing.T) {
	boundaries := append([]string{}, putBackBoundaries...)
	for _, at := range snapshotBoundaries {
		boundaries = append(boundaries, "displaced-"+at)
	}
	for _, currentAbsent := range []bool{false, true} {
		for _, at := range boundaries {
			t.Run(at, func(t *testing.T) {
				f := newPutBackFixture(t, false, currentAbsent)
				binding, _ := json.Marshal(f.original.binding)
				cmd := crashHelperCommand(preparationCrashRole)
				cmd.Env = append(cmd.Env, "HATAORI_PUT_BACK_CRASH="+at, "HATAORI_PUT_BACK_STATE="+f.stateDir, "HATAORI_PUT_BACK_SOURCE="+f.sourceDir, "HATAORI_PUT_BACK_ORIGINAL_BINDING="+string(binding), "HATAORI_PUT_BACK_ORIGINAL_DIGEST="+f.original.digest, "HATAORI_PUT_BACK_CURRENT="+f.current)
				out, err := cmd.CombinedOutput()
				var exited *osexec.ExitError
				if !errors.As(err, &exited) || exited.ExitCode() != 74 {
					t.Fatalf("not an injected own-process exit: %v %s", err, out)
				}
				b := putBackBinding{f.original.binding, f.original.digest, f.current}
				raw, err := os.ReadFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()))
				published := at == "published" || at == "publication-synced" || at == "verified"
				if !published {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatal("unfinished operation published")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					ref, err := verifyPutBack(raw, b)
					if err != nil {
						t.Fatal("published record incomplete")
					}
					assertPutBackContents(t, f, ref, false, currentAbsent)
				}
				state, err := os.OpenRoot(f.stateDir)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
				f.preparations = &putBackPreparations{snapshots: &fileSnapshots{state: state}}
				assertPutBackContents(t, f, f.prepare(t), false, currentAbsent)
			})
		}
	}
}

type putBackStatFixture struct {
	os.FileInfo
	sys any
}

func (f putBackStatFixture) Sys() any { return f.sys }

// Explicit normalized ownership facts supplement real filesystem fixtures.
func TestPutBackPreparationOwnership(t *testing.T) {
	f := newSnapshotRoots(t)
	w := f.put(t, "file", []byte("bytes"))
	file, err := f.source.Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	for _, sys := range []any{nil, (*syscall.Stat_t)(nil), &syscall.Stat_t{Uid: uint32(os.Geteuid() + 1)}} {
		if putBackStatOwned(putBackStatFixture{st, sys}, false) {
			t.Fatal("unknown/foreign ownership accepted")
		}
	}
}

func TestPutBackPreparationUnsupportedPrivacyPlatform(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("non-Linux refusal is verified by macOS CI")
	}
	f := newSnapshotRoots(t)
	w := f.put(t, "file", []byte("bytes"))
	b := snapshotBinding{"scope", w.path, w.was}
	p := &putBackPreparations{snapshots: f.snapshots}
	// Seed a real, complete canonical envelope so a missing file cannot make
	// this refusal pass independently of the supported-platform privacy guard.
	if err := os.Mkdir(filepath.Join(f.stateDir, snapshotDirectory), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(snapshotEnvelope{Binding: b, Content: []byte("bytes")})
	if err := os.WriteFile(filepath.Join(f.stateDir, snapshotDirectory, b.name()), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := snapshotVerify(raw, b)
	if err != nil {
		t.Fatal(err)
	}
	before := putBackStateBytes(t, f.stateDir)
	if ref, err := p.prepare(f.source, original, "scope", w, w.was); err == nil || ref != (putBackRef{}) {
		t.Fatal("unsupported privacy platform accepted")
	}
	after := putBackStateBytes(t, f.stateDir)
	if len(before) != len(after) {
		t.Fatal("unsupported platform created private state")
	}
	for path, raw := range before {
		if !bytes.Equal(raw, after[path]) {
			t.Fatal("unsupported platform changed state")
		}
	}
}

func TestPutBackPreparationRecordBinding(t *testing.T) {
	f := newPutBackFixture(t, false, false)
	ref := f.prepare(t)
	path := filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name())
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record putBackRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	record.Binding.Original.Scope = "foreign"
	changed, _ := json.Marshal(record)
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	ref.digest = versionOf(string(changed))
	if _, err := f.preparations.read(ref, f.original, "scope", f.w, f.current); err == nil {
		t.Fatal("stored foreign binding accepted")
	}
}

func TestPutBackPreparationEmptyAndOriginalAgain(t *testing.T) {
	for _, content := range [][]byte{{}, []byte("original\x00\xff\r\n")} {
		f := newPutBackFixture(t, false, false)
		f.current = f.put(t, f.w.path, content).was
		ref := f.prepare(t)
		got, err := f.preparations.read(ref, f.original, "scope", f.w, f.current)
		if err != nil || got.DisplacedAbsent || !bytes.Equal(got.Displaced, content) || got.OriginalAbsent || string(got.Original) != "original\x00\xff\r\n" {
			t.Fatal("empty/original version identity changed")
		}
	}
}

func TestPutBackPreparationCanonicalRecord(t *testing.T) {
	f := newPutBackFixture(t, false, false)
	ref := f.prepare(t)
	path := filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name())
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, changed := range [][]byte{
		append(append([]byte{}, raw...), []byte("{}")...),
		append(append([]byte{}, raw...), ' '),
		bytes.Replace(raw, []byte(`"DisplacedDigest":`), []byte(`"DisplacedDigest":"ignored duplicate","DisplacedDigest":`), 1),
		bytes.Replace(raw, []byte(`"DisplacedDigest":`), []byte(`"Unknown":0,"DisplacedDigest":`), 1),
	} {
		if err := os.WriteFile(path, changed, 0o600); err != nil {
			t.Fatal(err)
		}
		ref.digest = versionOf(string(changed))
		if _, err := f.preparations.read(ref, f.original, "scope", f.w, f.current); err == nil {
			t.Fatal("noncanonical prepared record accepted")
		}
	}
}

func TestPutBackPreparationPublicationRace(t *testing.T) {
	for _, kind := range []string{"identical", "corrupt", "symlink"} {
		f := newPutBackFixture(t, false, false)
		originalRef := f.prepare(t)
		path := filepath.Join(f.stateDir, snapshotDirectory, originalRef.binding.name())
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "valid-record")
		if err := os.WriteFile(outside, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		expected := raw
		if kind == "corrupt" {
			expected = []byte("competing incomplete record")
		}
		f.preparations.hook = func(at string) error {
			if at != "temp-synced" {
				return nil
			}
			if kind == "symlink" {
				return os.Symlink(outside, path)
			}
			return os.WriteFile(path, expected, 0o600)
		}
		ref, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current)
		if kind == "identical" {
			if err != nil || ref != originalRef {
				t.Fatal("identical competing publication was not reused")
			}
		} else if err == nil || ref != (putBackRef{}) {
			t.Fatal("unsafe competing publication accepted")
		}
		got, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Equal(got, expected) {
			t.Fatal("competing record overwritten")
		}
		st, statErr := os.Lstat(path)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if kind == "symlink" && st.Mode()&os.ModeSymlink == 0 {
			t.Fatal("competing symlink replaced")
		}
		if !putBackCurrent(f.source, f.w.path, f.current) {
			t.Fatal("publication race changed source")
		}
	}
}

func TestPutBackPreparationAbsentSymlinks(t *testing.T) {
	for _, kind := range []string{"file", "parent"} {
		f := newPutBackFixture(t, false, true)
		if kind == "file" {
			if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), filepath.Join(f.sourceDir, f.w.path)); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.Rename(filepath.Join(f.sourceDir, "notes"), filepath.Join(f.sourceDir, "saved")); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			// The target exists but held is absent. Following it would falsely
			// accept absence; the untracked sentinel remains visible unchanged.
			if err := os.WriteFile(filepath.Join(outside, "untracked"), []byte("unrelated untracked content"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(f.sourceDir, "notes")); err != nil {
				t.Fatal(err)
			}
		}
		before := putBackStateBytes(t, f.stateDir)
		if ref, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current); err == nil || ref != (putBackRef{}) {
			t.Fatal("symlink interpreted as absence")
		}
		after := putBackStateBytes(t, f.stateDir)
		if len(before) != len(after) {
			t.Fatal("absent symlink refusal created state")
		}
		for path, raw := range before {
			if !bytes.Equal(raw, after[path]) {
				t.Fatal("absent symlink refusal changed snapshot")
			}
		}
	}
}
