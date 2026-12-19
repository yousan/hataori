package supervisor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const heldReleaseCrashExit = 73

func heldReleaseCrashRequests() (heldContentRequest, heldContentRequest, heldContentRequest) {
	target := heldReleaseRequest("crash-target", 1)
	other := heldReleaseRequest("other-consumed", 1)
	other.Path = "notes/other"
	next := other
	next.ID, next.Revision, next.DisplayedHash = "other-current", 2, versionOf("other replacement")
	return target, other, next
}

// Each crash happens while consume owns the flock. A separate test process then
// opens the retained files: neither deferred cleanup nor in-memory state can
// supply replay protection. These are application-owned facts, not service output.
func TestHeldReleaseLedgerProcessExit(t *testing.T) {
	for _, boundary := range []string{
		"record-partial", "record-written", "file-synced", "directory-synced",
		"witness-partial", "verified",
	} {
		t.Run(boundary, func(t *testing.T) {
			l, dir := newHeldReleaseLedger(t)
			ctx := context.Background()
			target, other, next := heldReleaseCrashRequests()
			admitHeldRelease(t, l, target)
			admitHeldRelease(t, l, other)
			if result, err := l.consume(ctx, other, heldReleaseObservation(other)); err != nil || result != heldContentFresh {
				t.Fatalf("seed unrelated consumption = %s %v", result, err)
			}
			admitHeldRelease(t, l, next)
			// Unknown recovery evidence must survive every open/inspect/refusal.
			if err := os.WriteFile(filepath.Join(dir, "scratch-evidence"), []byte("retain for diagnosis\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			live := filepath.Join(t.TempDir(), "held-file")
			liveBytes := []byte("live content is still held\n")
			if err := os.WriteFile(live, liveBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			before := heldReleaseCrashFiles(t, dir)
			heldReleaseCrashChild(t, dir, boundary, "consume", heldReleaseCrashExit)
			crashed := heldReleaseCrashFiles(t, dir)
			for name, raw := range before {
				if name == heldReleaseHistoryName {
					if !bytes.HasPrefix(crashed[name], raw) || len(crashed[name]) <= len(raw) {
						t.Fatal("crash did not retain prior journal bytes plus the consume append")
					}
				} else if !bytes.Equal(crashed[name], raw) {
					t.Fatalf("crash changed retained evidence %q", name)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "defer-ran")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("crash ran deferred cleanup: %v", err)
			}
			// Repeat with another fresh process to catch recovery that only
			// remembers consumption until its own process exits.
			for range 2 {
				heldReleaseCrashChild(t, dir, boundary, "reopen", 0)
				after := heldReleaseCrashFiles(t, dir)
				for name, raw := range crashed {
					if !bytes.Equal(after[name], raw) {
						t.Fatalf("recovery deleted or rewrote evidence %q", name)
					}
				}
				if raw, err := os.ReadFile(live); err != nil || !bytes.Equal(raw, liveBytes) {
					t.Fatalf("ledger recovery changed the unrelated live file: %q %v", raw, err)
				}
			}
		})
	}
}

func heldReleaseCrashFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = raw
	}
	return files
}

func heldReleaseCrashChild(t *testing.T, dir, boundary, mode string, wantExit int) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := osexec.CommandContext(ctx, executable, "-test.run=^TestHeldReleaseLedgerProcessExitHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "HATAORI_HELD_RELEASE_EXIT_HELPER="+mode,
		"HATAORI_HELD_RELEASE_EXIT_ROOT="+dir, "HATAORI_HELD_RELEASE_EXIT_BOUNDARY="+boundary)
	cmd.WaitDelay = time.Second
	// CombinedOutput waits and reaps on success, crash and timeout; the helper
	// creates no descendants. Never leave a child blocked on the ledger lock.
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("%s helper exceeded its deadline: %v\n%s", mode, ctx.Err(), output)
	}
	if cmd.ProcessState == nil || !cmd.ProcessState.Exited() || cmd.ProcessState.ExitCode() != wantExit {
		t.Fatalf("%s helper: want exit %d, got %v (%v)\n%s", mode, wantExit, cmd.ProcessState, err, output)
	}
	if mode == "consume" && !bytes.Contains(output, []byte("crash at "+boundary+"\n")) {
		t.Fatalf("helper exited without reaching %q: %s", boundary, output)
	}
}

func TestHeldReleaseLedgerProcessExitHelper(t *testing.T) {
	mode := os.Getenv("HATAORI_HELD_RELEASE_EXIT_HELPER")
	if mode == "" {
		t.Skip("subprocess helper")
	}
	dir := os.Getenv("HATAORI_HELD_RELEASE_EXIT_ROOT")
	boundary := os.Getenv("HATAORI_HELD_RELEASE_EXIT_BOUNDARY")
	l := reopenHeldReleaseLedger(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer func() {
		if err := ctx.Err(); err != nil {
			t.Errorf("ledger operations exhausted the helper deadline: %v", err)
		}
	}()
	target, other, next := heldReleaseCrashRequests()
	if mode == "consume" {
		defer os.WriteFile(filepath.Join(dir, "defer-ran"), []byte("unexpected cleanup"), 0o600)
		// Install only after seeding: the selected append belongs to target.
		l.hook = func(at string) error {
			if at == boundary {
				fmt.Printf("crash at %s\n", at)
				os.Exit(heldReleaseCrashExit)
			}
			return nil
		}
		result, err := l.consume(ctx, target, heldReleaseObservation(target))
		t.Fatalf("consume returned instead of crashing at %s: %s %v", boundary, result, err)
	}
	if mode != "reopen" {
		t.Fatalf("unknown helper mode %q", mode)
	}
	uncertain := boundary == "record-partial" || boundary == "witness-partial"
	if uncertain {
		if err := l.initialize(ctx); !errors.Is(err, errHeldReleaseLedger) {
			t.Fatalf("uncertain history was reinitialized: %v", err)
		}
		for _, request := range []heldContentRequest{target, other, next} {
			if _, err := l.inspect(ctx, request.Path); !errors.Is(err, errHeldReleaseLedger) {
				t.Fatalf("uncertain history inspection succeeded for %s: %v", request.ID, err)
			}
			if replay, err := l.admit(ctx, request); !errors.Is(err, errHeldReleaseLedger) || replay {
				t.Fatalf("uncertain admission = %v %v", replay, err)
			}
			if result, err := l.consume(ctx, request, heldReleaseObservation(request)); result != heldContentRefused || !errors.Is(err, errHeldReleaseLedger) {
				t.Fatalf("uncertain consumption = %s %v", result, err)
			}
		}
		return
	}
	if err := l.initialize(ctx); err != nil {
		t.Fatalf("reopen complete history: %v", err)
	}
	for _, request := range []heldContentRequest{target, other} {
		if replay, err := l.admit(ctx, request); err != nil || !replay {
			t.Fatalf("retained admission %s = %v %v", request.ID, replay, err)
		}
		for _, observation := range []heldContentObservation{heldReleaseObservation(request), {}} {
			if result, err := l.consume(ctx, request, observation); err != nil || result != heldContentReplay {
				t.Fatalf("consumption forgotten for %s: %s %v", request.ID, result, err)
			}
		}
	}
	for _, want := range []heldFreshnessState{
		{Current: target, Consumed: []heldContentRequest{target}},
		{Current: next, Consumed: []heldContentRequest{other}},
	} {
		got, err := l.inspect(ctx, want.Current.Path)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("retained history = %+v %v; want %+v", got, err, want)
		}
	}
	if replay, err := l.admit(ctx, next); err != nil || !replay {
		t.Fatalf("unrelated current request lost: %v %v", replay, err)
	}
	if result, err := l.consume(ctx, next, heldContentObservation{}); err == nil || result != heldContentRefused {
		t.Fatalf("opening history granted unobserved consumption: %s %v", result, err)
	}
}
