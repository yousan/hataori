package supervisor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func newHeldReleaseLedger(t *testing.T) (*heldReleaseLedger, string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("merged private-state ACL verification currently supports Linux only")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l := reopenHeldReleaseLedger(t, dir)
	if err := l.initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	return l, dir
}

func reopenHeldReleaseLedger(t *testing.T, dir string) *heldReleaseLedger {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return &heldReleaseLedger{state: root, scope: "scope"}
}

func heldReleaseRequest(id string, revision uint64) heldContentRequest {
	return heldContentRequest{id, revision, "scope", "notes/file", versionOf("shown")}
}

func heldReleaseObservation(r heldContentRequest) heldContentObservation {
	return heldContentObservation{r.Scope, r.Path, r.DisplayedHash}
}

func admitHeldRelease(t *testing.T, l *heldReleaseLedger, r heldContentRequest) {
	t.Helper()
	if replay, err := l.admit(context.Background(), r); err != nil || replay {
		t.Fatalf("admit = %v %v", replay, err)
	}
}

func TestHeldReleaseLedgerReopenRetainsConsumedIdentities(t *testing.T) {
	l, dir := newHeldReleaseLedger(t)
	ctx := context.Background()
	first := heldReleaseRequest("first", 1)
	admitHeldRelease(t, l, first)
	if result, err := l.consume(ctx, first, heldReleaseObservation(first)); err != nil || result != heldContentFresh {
		t.Fatalf("consume = %s %v", result, err)
	}
	l = reopenHeldReleaseLedger(t, dir)
	if replay, err := l.admit(ctx, first); err != nil || !replay {
		t.Fatalf("admit replay = %v %v", replay, err)
	}
	if result, err := l.consume(ctx, first, heldContentObservation{}); err != nil || result != heldContentReplay {
		t.Fatalf("replay after reopen = %s %v", result, err)
	}
	second := heldReleaseRequest("second", 2)
	second.DisplayedHash = versionOf("replacement")
	admitHeldRelease(t, l, second)
	if result, err := l.consume(ctx, second, heldReleaseObservation(second)); err != nil || result != heldContentFresh {
		t.Fatalf("second = %s %v", result, err)
	}
	other := heldReleaseRequest("other-file", 1)
	other.Path = "notes/other"
	admitHeldRelease(t, l, other)
	if result, err := l.consume(ctx, other, heldReleaseObservation(other)); err != nil || result != heldContentFresh {
		t.Fatalf("other file = %s %v", result, err)
	}
	l = reopenHeldReleaseLedger(t, dir)
	got, err := l.inspect(ctx, first.Path)
	if err != nil || got.Current != second || !reflect.DeepEqual(got.Consumed, []heldContentRequest{first, second}) {
		t.Fatalf("history = %+v %v", got, err)
	}
	got.Consumed[0].ID = "mutated"
	again, err := l.inspect(ctx, first.Path)
	if err != nil || again.Consumed[0] != first {
		t.Fatal("inspection changed retained history")
	}
	for _, r := range []heldContentRequest{first, second, other} {
		if result, err := l.consume(ctx, r, heldContentObservation{}); err != nil || result != heldContentReplay {
			t.Fatalf("old replay = %s %v", result, err)
		}
	}
}

func TestHeldReleaseLedgerCompleteTailTruncationCannotConsumeAgain(t *testing.T) {
	l, dir := newHeldReleaseLedger(t)
	r := heldReleaseRequest("request", 1)
	admitHeldRelease(t, l, r)
	path := filepath.Join(dir, heldReleaseHistoryName)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err != nil || result != heldContentFresh {
		t.Fatal("initial consumption failed", result, err)
	}
	if err := os.Truncate(path, st.Size()); err != nil {
		t.Fatal(err)
	}
	reopened := reopenHeldReleaseLedger(t, dir)
	if result, err := reopened.consume(context.Background(), r, heldReleaseObservation(r)); result == heldContentFresh || err == nil {
		t.Fatalf("confirmed consumption was forgotten after complete-frame truncation: %s %v", result, err)
	}
	if err := reopened.initialize(context.Background()); err == nil {
		t.Fatal("truncated history was reset")
	}
}

func TestHeldReleaseLedgerBindingAndIDReuseRefuse(t *testing.T) {
	l, dir := newHeldReleaseLedger(t)
	ctx := context.Background()
	r := heldReleaseRequest("request", 2)
	admitHeldRelease(t, l, r)
	before, err := os.ReadFile(filepath.Join(dir, heldReleaseHistoryName))
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*heldContentRequest){
		"scope":          func(r *heldContentRequest) { r.Scope = "other" },
		"path":           func(r *heldContentRequest) { r.Path = "notes/other" },
		"revision":       func(r *heldContentRequest) { r.Revision++ },
		"displayed hash": func(r *heldContentRequest) { r.DisplayedHash = versionOf("different") },
		"zero revision":  func(r *heldContentRequest) { r.Revision = 0 },
		"missing id":     func(r *heldContentRequest) { r.ID = "" },
		"unknown hash":   func(r *heldContentRequest) { r.DisplayedHash = "unknown" },
		"invalid path":   func(r *heldContentRequest) { r.Path = "../outside" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := r
			change(&bad)
			if _, err := l.admit(ctx, bad); err == nil {
				t.Fatal("conflicting/invalid admission accepted")
			}
			if result, err := l.consume(ctx, bad, heldReleaseObservation(bad)); result == heldContentFresh || err == nil {
				t.Fatalf("wrong binding = %s %v", result, err)
			}
		})
	}
	old := r
	old.ID = "old"
	old.Revision--
	if _, err := l.admit(ctx, old); err == nil {
		t.Fatal("revision moved backwards")
	}
	for _, observed := range []heldContentObservation{
		{"other", r.Path, r.DisplayedHash}, {r.Scope, "notes/other", r.DisplayedHash},
		{r.Scope, r.Path, versionOf("changed")}, {r.Scope, r.Path, ""},
	} {
		if result, _ := l.consume(ctx, r, observed); result == heldContentFresh {
			t.Fatal("wrong observation consumed")
		}
	}
	wrongScope := reopenHeldReleaseLedger(t, dir)
	wrongScope.scope = "other"
	if _, err := wrongScope.inspect(ctx, r.Path); err == nil {
		t.Fatal("wrong repository binding accepted")
	}
	after, err := os.ReadFile(filepath.Join(dir, heldReleaseHistoryName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("refusal changed history")
	}
	// Superseded but unconsumed IDs are still retained and cannot be reused.
	next := heldReleaseRequest("next", 3)
	admitHeldRelease(t, l, next)
	if result, _ := l.consume(ctx, r, heldReleaseObservation(r)); result != heldContentRefused {
		t.Fatal("superseded request consumed")
	}
	conflict := r
	conflict.Revision = 4
	if _, err := l.admit(ctx, conflict); err == nil {
		t.Fatal("superseded ID reused")
	}
}

func TestHeldReleaseLedgerConcurrentConsumersSerializeAcrossHandles(t *testing.T) {
	first, dir := newHeldReleaseLedger(t)
	second := reopenHeldReleaseLedger(t, dir)
	r := heldReleaseRequest("request", 1)
	admitHeldRelease(t, first, r)
	ready, release, attempted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	first.hook = func(at string) error {
		if at == "before-append" {
			close(ready)
			<-release
		}
		return nil
	}
	second.hook = func(at string) error {
		if at == "lock-contended" || at == "loaded" {
			once.Do(func() { close(attempted) })
		}
		return nil
	}
	type answer struct {
		result heldFreshnessResult
		err    error
	}
	answers := make(chan answer, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		result, err := first.consume(ctx, r, heldReleaseObservation(r))
		answers <- answer{result, err}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("first consumer did not reach append")
	}
	go func() {
		result, err := second.consume(ctx, r, heldReleaseObservation(r))
		answers <- answer{result, err}
	}()
	select {
	case <-attempted:
	case <-ctx.Done():
		close(release)
		t.Fatal("second consumer did not attempt access")
	}
	close(release)
	counts := make(map[heldFreshnessResult]int)
	for range 2 {
		select {
		case a := <-answers:
			if a.err != nil {
				t.Fatal(a.err)
			}
			counts[a.result]++
		case <-ctx.Done():
			t.Fatal("consumers did not finish")
		}
	}
	if counts[heldContentFresh] != 1 || counts[heldContentReplay] != 1 {
		t.Fatalf("consumption results = %v", counts)
	}
	state, err := reopenHeldReleaseLedger(t, dir).inspect(ctx, r.Path)
	if err != nil || len(state.Consumed) != 1 || state.Consumed[0] != r {
		t.Fatalf("serialized history = %+v %v", state, err)
	}
}

func TestHeldReleaseLedgerInterruptedAppendRecoversOrRefuses(t *testing.T) {
	for _, boundary := range []string{"before-append", "record-partial", "record-written", "file-synced", "directory-synced", "witness-created", "witness-partial", "witness-written", "witness-synced", "witness-directory-synced", "verified"} {
		t.Run(boundary, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			r := heldReleaseRequest("request", 1)
			admitHeldRelease(t, l, r)
			l.hook = func(at string) error {
				if at == boundary {
					return errors.New("interrupted")
				}
				return nil
			}
			if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
				t.Fatalf("interrupted call = %s %v", result, err)
			}
			prior, err := os.ReadFile(filepath.Join(dir, heldReleaseHistoryName))
			if err != nil {
				t.Fatal(err)
			}
			reopened := reopenHeldReleaseLedger(t, dir)
			if boundary == "record-partial" || boundary == "witness-created" || boundary == "witness-partial" {
				if result, err := reopened.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
					t.Fatal("torn record accepted")
				}
				if err := reopened.initialize(context.Background()); err == nil {
					t.Fatal("torn history reset")
				}
				after, _ := os.ReadFile(filepath.Join(dir, heldReleaseHistoryName))
				if !bytes.Equal(prior, after) {
					t.Fatal("torn history changed")
				}
				return
			}
			state, err := reopened.inspect(context.Background(), r.Path)
			if err != nil {
				t.Fatal(err)
			}
			want := heldContentReplay
			if boundary == "before-append" {
				want = heldContentFresh
				if len(state.Consumed) != 0 {
					t.Fatal("prior state not retained")
				}
			} else if !reflect.DeepEqual(state.Consumed, []heldContentRequest{r}) {
				t.Fatal("complete consumption lost")
			}
			if result, err := reopened.consume(context.Background(), r, heldReleaseObservation(r)); err != nil || result != want {
				t.Fatalf("recovery = %s %v; want %s", result, err, want)
			}
		})
	}
}

func TestHeldReleaseLedgerInvalidWitnessRefuses(t *testing.T) {
	for _, damage := range []string{"truncated", "checksum", "symlink", "public", "unexpected sequence"} {
		t.Run(damage, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			r := heldReleaseRequest("request", 1)
			admitHeldRelease(t, l, r)
			path := filepath.Join(dir, (heldReleaseHead{Sequence: 2}).name())
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch damage {
			case "truncated":
				err = os.WriteFile(path, raw[:len(raw)/2], 0o600)
			case "checksum":
				raw[len(raw)/2] ^= 1
				err = os.WriteFile(path, raw, 0o600)
			case "symlink":
				saved := filepath.Join(dir, "saved-head")
				err = os.Rename(path, saved)
				if err == nil {
					err = os.Symlink(saved, path)
				}
			case "public":
				err = os.Chmod(path, 0o644)
			case "unexpected sequence":
				err = os.WriteFile(filepath.Join(dir, (heldReleaseHead{Sequence: 9}).name()), raw, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
				t.Fatal("uncertain head witness accepted")
			}
			if err := l.initialize(context.Background()); err == nil {
				t.Fatal("uncertain head witness reset")
			}
		})
	}
}

func TestHeldReleaseLedgerWitnessSyncFailureNeverReportsFresh(t *testing.T) {
	for _, failure := range []string{"new witness sync", "existing witness sync", "directory after witness"} {
		t.Run(failure, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			r := heldReleaseRequest("request", 1)
			admitHeldRelease(t, l, r)
			witness := (heldReleaseHead{Sequence: 3}).name()
			if failure == "existing witness sync" {
				witness = (heldReleaseHead{Sequence: 2}).name()
			}
			l.syncFn = func(f *os.File) error {
				if failure != "directory after witness" && f.Name() == witness {
					return errors.New("witness sync failed")
				}
				return f.Sync()
			}
			l.hook = func(at string) error {
				if failure == "directory after witness" && at == "witness-synced" {
					l.syncFn = func(f *os.File) error {
						st, err := f.Stat()
						if err != nil {
							return err
						}
						if st.IsDir() {
							return errors.New("directory sync failed")
						}
						return f.Sync()
					}
				}
				return nil
			}
			if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
				t.Fatalf("witness failure = %s %v", result, err)
			}
			want := heldContentReplay
			if failure == "existing witness sync" {
				want = heldContentFresh
			}
			if result, err := reopenHeldReleaseLedger(t, dir).consume(context.Background(), r, heldReleaseObservation(r)); err != nil || result != want {
				t.Fatalf("witness recovery = %s %v; want %s", result, err, want)
			}
		})
	}
}

func TestHeldReleaseLedgerMissingJournalWithWitnessesCannotInitialize(t *testing.T) {
	l, dir := newHeldReleaseLedger(t)
	r := heldReleaseRequest("request", 1)
	admitHeldRelease(t, l, r)
	if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err != nil || result != heldContentFresh {
		t.Fatal(result, err)
	}
	saved := filepath.Join(t.TempDir(), "saved-journal")
	if err := os.Rename(filepath.Join(dir, heldReleaseHistoryName), saved); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	reopened := reopenHeldReleaseLedger(t, dir)
	if err := reopened.initialize(context.Background()); err == nil {
		t.Fatal("missing journal reset beside confirmed witnesses")
	}
	if result, err := reopened.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
		t.Fatal("missing journal accepted")
	}
	after, err := os.ReadFile(saved)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("retained journal changed")
	}
}

func TestHeldReleaseLedgerPersistenceAndCancellationNeverReportFresh(t *testing.T) {
	for _, failure := range []string{"file sync", "directory sync", "cancel"} {
		t.Run(failure, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			r := heldReleaseRequest("request", 1)
			admitHeldRelease(t, l, r)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l.hook = func(at string) error {
				if at == "before-append" {
					l.syncFn = func(f *os.File) error {
						st, err := f.Stat()
						if err != nil {
							return err
						}
						if failure == "file sync" && !st.IsDir() || failure == "directory sync" && st.IsDir() {
							return errors.New("sync failed")
						}
						return f.Sync()
					}
				}
				if failure == "cancel" && at == "record-written" {
					cancel()
				}
				return nil
			}
			if result, err := l.consume(ctx, r, heldReleaseObservation(r)); result == heldContentFresh || err == nil {
				t.Fatalf("failed persistence = %s %v", result, err)
			}
			// A complete but uncertain append can only recover as consumed, never
			// become a second fresh result after its successful durable retry.
			if result, err := reopenHeldReleaseLedger(t, dir).consume(context.Background(), r, heldReleaseObservation(r)); err != nil || result != heldContentReplay {
				t.Fatalf("uncertain retry = %s %v", result, err)
			}
		})
	}
}

func TestHeldReleaseLedgerCorruptHistoryAndPrivateStateRefuse(t *testing.T) {
	for _, damage := range []string{"empty", "truncated", "checksum", "binding", "symlink", "hardlink", "public file", "public root"} {
		t.Run(damage, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			r := heldReleaseRequest("request", 1)
			admitHeldRelease(t, l, r)
			path := filepath.Join(dir, heldReleaseHistoryName)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch damage {
			case "empty":
				err = os.WriteFile(path, nil, 0o600)
			case "truncated":
				err = os.WriteFile(path, raw[:len(raw)-1], 0o600)
			case "checksum":
				raw[len(raw)-4] ^= 1
				err = os.WriteFile(path, raw, 0o600)
			case "binding":
				raw = bytes.ReplaceAll(raw, []byte("scope"), []byte("other"))
				err = os.WriteFile(path, raw, 0o600)
			case "symlink":
				err = os.Rename(path, path+"-saved")
				if err == nil {
					err = os.Symlink(path+"-saved", path)
				}
			case "hardlink":
				err = os.Link(path, path+"-alias")
			case "public file":
				err = os.Chmod(path, 0o640)
			case "public root":
				err = os.Chmod(dir, 0o750)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(path)
			if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); result == heldContentFresh || err == nil {
				t.Fatal("unsafe history/state accepted")
			}
			if err := l.initialize(context.Background()); err == nil {
				t.Fatal("unsafe history reset")
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) {
				t.Fatal("refusal changed history")
			}
		})
	}
}

func TestHeldReleaseLedgerAdmissionBoundsRetainInspectableHistory(t *testing.T) {
	for _, bound := range []string{"requests", "bytes"} {
		t.Run(bound, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			ctx := context.Background()
			r := heldReleaseRequest("request", 1)
			admitHeldRelease(t, l, r)
			if result, err := l.consume(ctx, r, heldReleaseObservation(r)); err != nil || result != heldContentFresh {
				t.Fatal(result, err)
			}
			before, err := os.ReadFile(filepath.Join(dir, heldReleaseHistoryName))
			if err != nil {
				t.Fatal(err)
			}
			if bound == "requests" {
				l.maxRequests = 1
			} else {
				l.maxBytes = len(before)
			}
			if _, err := l.admit(ctx, heldReleaseRequest("new", 2)); err == nil {
				t.Fatal("full repository admitted new identity")
			}
			if result, err := l.consume(ctx, r, heldReleaseObservation(r)); err != nil || result != heldContentReplay {
				t.Fatal("full repository lost replay", result, err)
			}
			state, err := l.inspect(ctx, r.Path)
			if err != nil || !reflect.DeepEqual(state.Consumed, []heldContentRequest{r}) {
				t.Fatal("full history not inspectable", state, err)
			}
			if err := l.initialize(ctx); err != nil {
				t.Fatal("existing full history could not be verified", err)
			}
			after, _ := os.ReadFile(filepath.Join(dir, heldReleaseHistoryName))
			if !bytes.Equal(before, after) {
				t.Fatal("full history reset")
			}
		})
	}
}

func TestHeldReleaseLedgerByteBoundKeepsRoomForAdmittedConsumes(t *testing.T) {
	l, dir := newHeldReleaseLedger(t)
	ctx := context.Background()
	// Long IDs with characters JSON escapes make each frame large, as in #1824.
	id := func(n int) string { return fmt.Sprintf("%d-%s", n, strings.Repeat("<", 200)) }
	l.maxBytes = 16 << 10
	// A replaced request is no longer consumable, so it must not hold room.
	replaced := heldReleaseRequest(id(0), 1)
	admitHeldRelease(t, l, replaced)
	var admitted []heldContentRequest
	for n := 1; ; n++ {
		if n > 100 {
			t.Fatal("byte bound never refused admission")
		}
		r := heldReleaseRequest(id(n), uint64(n+1))
		if n > 1 {
			r.Path = fmt.Sprintf("notes/file-%d", n)
			r.Revision = 1
		}
		if _, err := l.admit(ctx, r); err != nil {
			break
		}
		admitted = append(admitted, r)
	}
	if len(admitted) < 3 {
		t.Fatalf("only %d requests admitted", len(admitted))
	}
	for _, r := range admitted {
		if result, err := l.consume(ctx, r, heldReleaseObservation(r)); err != nil || result != heldContentFresh {
			t.Fatalf("admitted %q not consumable once the bound was reached: %s %v", r.ID[:2], result, err)
		}
		if result, err := l.consume(ctx, r, heldReleaseObservation(r)); err != nil || result != heldContentReplay {
			t.Fatalf("replay = %s %v", result, err)
		}
	}
	if result, err := l.consume(ctx, replaced, heldReleaseObservation(replaced)); err == nil || result == heldContentFresh {
		t.Fatal("replaced request consumed", result, err)
	}
	if st, err := os.Stat(filepath.Join(dir, heldReleaseHistoryName)); err != nil || st.Size() > int64(l.maxBytes) {
		t.Fatal("history exceeded its byte bound", st, err)
	}
}

func TestHeldReleaseLedgerMissingAndUnknownStateNeverReset(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("private-state creation is unsupported")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l := reopenHeldReleaseLedger(t, dir)
	r := heldReleaseRequest("request", 1)
	if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
		t.Fatal("missing history implicitly initialized")
	}
	sentinel := filepath.Join(dir, "unknown")
	if err := os.WriteFile(sentinel, []byte("unrelated work"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.initialize(context.Background()); err == nil {
		t.Fatal("unknown repository initialized")
	}
	if raw, err := os.ReadFile(sentinel); err != nil || string(raw) != "unrelated work" {
		t.Fatal("unknown file changed")
	}
	if _, err := os.Stat(filepath.Join(dir, heldReleaseHistoryName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("history created beside unknown state")
	}
}

func TestHeldReleaseLedgerPrivateACLUncertaintyRefuses(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux ACL fixture")
	}
	l, dir := newHeldReleaseLedger(t)
	r := heldReleaseRequest("request", 1)
	admitHeldRelease(t, l, r)
	// Install a kernel-validated POSIX ACL containing an additional named user.
	acl := []byte{2, 0, 0, 0, 1, 0, 6, 0, 255, 255, 255, 255, 2, 0, 4, 0, 254, 255, 0, 0, 4, 0, 0, 0, 255, 255, 255, 255, 16, 0, 4, 0, 255, 255, 255, 255, 32, 0, 0, 0, 255, 255, 255, 255}
	err := unix.Setxattr(filepath.Join(dir, heldReleaseHistoryName), "system.posix_acl_access", acl, 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		t.Skip("filesystem has no ACL support")
	}
	if err != nil {
		t.Fatal(err)
	}
	if result, err := l.consume(context.Background(), r, heldReleaseObservation(r)); err == nil || result == heldContentFresh {
		t.Fatal("effective ACL accepted")
	}
}

func TestHeldReleaseLedgerUnsupportedPrivacyRefuses(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("non-Linux refusal")
	}
	l := reopenHeldReleaseLedger(t, t.TempDir())
	if err := l.initialize(context.Background()); err == nil {
		t.Fatal("unverified platform accepted")
	}
}
