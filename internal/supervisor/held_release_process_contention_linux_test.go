package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

const heldReleaseProcessEnv = "HATAORI_HELD_RELEASE_CONTENTION_HELPER"

// These are normalized, synthetic content facts in disposable directories.
// Fresh consumption is never permission to modify a live file or clear a mark.
func heldReleaseProcessRequests() (heldContentRequest, heldContentRequest, heldContentRequest) {
	target := heldReleaseRequest("competing-request", 1)
	prior := heldReleaseRequest("other-prior", 1)
	prior.Path = "notes/other"
	current := prior
	current.ID, current.Revision = "other-current", 2
	current.DisplayedHash = versionOf("other replacement")
	return target, prior, current
}

func TestHeldReleaseLedgerCompetingProcessesConsumeOnce(t *testing.T) {
	l, dir := newHeldReleaseLedger(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	target, prior, other := heldReleaseProcessRequests()
	admitHeldRelease(t, l, target)
	admitHeldRelease(t, l, prior)
	if got, err := l.consume(ctx, prior, heldReleaseObservation(prior)); err != nil || got != heldContentFresh {
		t.Fatalf("seed unrelated history = %s %v", got, err)
	}
	admitHeldRelease(t, l, other)

	// Content fixtures live outside the private ledger, which is never reset.
	fixtures := t.TempDir()
	for name, content := range map[string]string{"target": "shown", "unrelated": "other replacement"} {
		if err := os.WriteFile(filepath.Join(fixtures, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	initial := snapshotHeldReleaseProcessFiles(t, dir)
	content := snapshotHeldReleaseProcessFiles(t, fixtures)
	first := startHeldReleaseProcess(t, ctx, dir, "first")
	second := startHeldReleaseProcess(t, ctx, dir, "second")
	// Both subprocesses have independently opened the same ledger before
	// either crosses the explicit stdin barrier into consume.
	first.expect(t, "ready")
	second.expect(t, "ready")
	first.send(t, "consume")
	first.expect(t, "before-append")
	second.send(t, "consume")
	// Hold the first transaction until the second actually tries its flock.
	// A compiling no-flock control fails this named assertion deterministically.
	second.expect(t, "lock-contended")
	first.send(t, "append")
	first.expect(t, "result=fresh")
	second.expect(t, "result=replay")
	first.wait(t)
	second.wait(t)

	reopened := reopenHeldReleaseLedger(t, dir)
	assertHeldReleaseProcessHistory(t, ctx, reopened, target, []heldContentRequest{target})
	assertHeldReleaseProcessHistory(t, ctx, reopened, other, []heldContentRequest{prior})
	afterRace := snapshotHeldReleaseProcessFiles(t, dir)
	assertHeldReleaseProcessFiles(t, initial, afterRace, true)
	if len(afterRace) != len(initial)+1 {
		t.Fatalf("exactly one consumption witness: before=%d after=%d", len(initial), len(afterRace))
	}

	third := startHeldReleaseProcess(t, ctx, dir, "reopen")
	third.expect(t, "ready")
	third.send(t, "consume")
	third.expect(t, "result=replay")
	// A reopened replay must not append or replace even one byte/file.
	assertHeldReleaseProcessFiles(t, afterRace, snapshotHeldReleaseProcessFiles(t, dir), false)
	third.send(t, "other")
	third.expect(t, "other=fresh")
	third.expect(t, "other=replay")
	third.wait(t)

	reopened = reopenHeldReleaseLedger(t, dir)
	assertHeldReleaseProcessHistory(t, ctx, reopened, target, []heldContentRequest{target})
	assertHeldReleaseProcessHistory(t, ctx, reopened, other, []heldContentRequest{prior, other})
	final := snapshotHeldReleaseProcessFiles(t, dir)
	assertHeldReleaseProcessFiles(t, afterRace, final, true)
	if len(final) != len(afterRace)+1 {
		t.Fatalf("unrelated path consumed once: before=%d after=%d", len(afterRace), len(final))
	}
	assertHeldReleaseProcessFiles(t, content, snapshotHeldReleaseProcessFiles(t, fixtures), false)
}

func assertHeldReleaseProcessHistory(t *testing.T, ctx context.Context, l *heldReleaseLedger, current heldContentRequest, consumed []heldContentRequest) {
	t.Helper()
	got, err := l.inspect(ctx, current.Path)
	if err != nil || got.Current != current || !reflect.DeepEqual(got.Consumed, consumed) {
		t.Fatalf("retained history for %s = %+v %v; want current=%+v consumed=%+v", current.Path, got, err, current, consumed)
	}
}

type heldReleaseProcessFile struct {
	info os.FileInfo
	raw  []byte
}

func snapshotHeldReleaseProcessFiles(t *testing.T, dir string) map[string]heldReleaseProcessFile {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]heldReleaseProcessFile)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("fixture entry %s: %v %v", entry.Name(), info, err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = heldReleaseProcessFile{info, raw}
	}
	return files
}

func assertHeldReleaseProcessFiles(t *testing.T, before, after map[string]heldReleaseProcessFile, appended bool) {
	t.Helper()
	if !appended && len(before) != len(after) {
		t.Fatalf("preserved file count: before=%d after=%d", len(before), len(after))
	}
	for name, old := range before {
		got, ok := after[name]
		if !ok || !os.SameFile(old.info, got.info) {
			t.Fatalf("preserved inode for %s: missing or replaced (including journal lock inode)", name)
		}
		if appended && name == heldReleaseHistoryName {
			if len(got.raw) <= len(old.raw) || !bytes.HasPrefix(got.raw, old.raw) {
				t.Fatalf("append-only journal bytes were not preserved")
			}
		} else if !bytes.Equal(old.raw, got.raw) {
			t.Fatalf("preserved bytes changed for %s", name)
		}
	}
}

type heldReleaseProcess struct {
	ctx    context.Context
	stdin  io.WriteCloser
	lines  <-chan string
	done   <-chan error
	stderr *bytes.Buffer
}

func startHeldReleaseProcess(t *testing.T, parent context.Context, dir, role string) *heldReleaseProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	cmd := osexec.CommandContext(ctx, os.Args[0], "-test.run=^TestHeldReleaseLedgerContentionProcessHelper$", "-test.count=1", "-test.timeout=9s")
	cmd.Env = append(os.Environ(), heldReleaseProcessEnv+"="+role, "HATAORI_HELD_RELEASE_CONTENTION_DIR="+dir)
	// An orphan cannot outlive this test process; signals target our direct child.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = time.Second
	stderr := new(bytes.Buffer)
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		cancel()
		t.Fatal(err)
	}
	lines, done := make(chan string, 16), make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
			}
		}
		close(lines)
		scanErr := scanner.Err()
		err := cmd.Wait()
		if err == nil {
			err = scanErr
		}
		done <- err
		close(done)
	}()
	t.Cleanup(func() {
		stdin.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("contention helper cleanup exceeded bound")
		}
	})
	return &heldReleaseProcess{ctx, stdin, lines, done, stderr}
}

func (p *heldReleaseProcess) send(t *testing.T, command string) {
	t.Helper()
	if _, err := fmt.Fprintln(p.stdin, command); err != nil {
		t.Fatalf("send helper barrier %q: %v", command, err)
	}
}

func (p *heldReleaseProcess) expect(t *testing.T, want string) {
	t.Helper()
	select {
	case got, ok := <-p.lines:
		if !ok || got != want {
			t.Fatalf("process boundary %q: got %q (open=%v)", want, got, ok)
		}
	case <-p.ctx.Done():
		t.Fatalf("process boundary %q exceeded bound: %v", want, p.ctx.Err())
	}
}

func (p *heldReleaseProcess) wait(t *testing.T) {
	t.Helper()
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatalf("contention helper exit: %v\n%s", err, p.stderr.String())
		}
	case <-p.ctx.Done():
		t.Fatalf("contention helper exit exceeded bound: %v", p.ctx.Err())
	}
}

// This helper is selected only through its exact -test.run name. It does not
// register with or change the package's shared TestMain/crash helper registry.
func TestHeldReleaseLedgerContentionProcessHelper(t *testing.T) {
	role := os.Getenv(heldReleaseProcessEnv)
	if role == "" {
		t.Skip("only runs as an explicit contention subprocess")
	}
	if role != "first" && role != "second" && role != "reopen" {
		t.Fatalf("unknown contention helper role %q", role)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	l := reopenHeldReleaseLedger(t, os.Getenv("HATAORI_HELD_RELEASE_CONTENTION_DIR"))
	input := bufio.NewScanner(os.Stdin)
	barrier := func(want string) error {
		if !input.Scan() || input.Text() != want {
			return fmt.Errorf("helper barrier %q was not received: %v", want, input.Err())
		}
		return nil
	}
	fmt.Println("ready")
	if err := barrier("consume"); err != nil {
		t.Fatal(err)
	}
	announced := false
	l.hook = func(at string) error {
		if role == "first" && at == "before-append" {
			fmt.Println("before-append")
			return barrier("append")
		}
		if role == "second" && !announced && (at == "lock-contended" || at == "loaded") {
			announced = true
			fmt.Println(at)
		}
		return nil
	}
	target, _, other := heldReleaseProcessRequests()
	result, err := l.consume(ctx, target, heldReleaseObservation(target))
	if err != nil {
		t.Fatalf("consume target: %v", err)
	}
	fmt.Printf("result=%s\n", result)
	if role == "reopen" {
		if err := barrier("other"); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			result, err := l.consume(ctx, other, heldReleaseObservation(other))
			if err != nil {
				t.Fatalf("consume unrelated request: %v", err)
			}
			fmt.Printf("other=%s\n", result)
		}
	}
}
