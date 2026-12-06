package host

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

func TestProcessTableLiveness(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ended bool
	}{{"running", false}, {"zombie", true}, {"unrelated", true}} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", "process", tc.name+"-linux.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if got := processEnded(b, 12345, "/state/session"); got != tc.ended {
				t.Fatalf("processEnded: %v, want %v; capture %q", got, tc.ended, b)
			}
			if processEnded(b, 54321, "/state/session") {
				t.Fatal("a different PID's row proves an end")
			}
		})
	}
}

func TestUnknownProcessInspectionDoesNotProveExit(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "process", "unrelated-linux.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string][]byte{
		"empty":               nil,
		"truncated":           b[:len(b)-1],
		"multiple":            append(bytes.Clone(b), b...),
		"unknown-state":       bytes.Replace(b, []byte("Ss"), []byte("?"), 1),
		"unavailable-bracket": bytes.Replace(b, []byte("python3 -"), []byte("[hataori]"), 1),
		"unavailable-parens":  bytes.Replace(b, []byte("python3 -"), []byte("(hataori)"), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if processEnded(bad, 12345, "/state/session") {
				t.Fatalf("unknown process row proves an end: %q", bad)
			}
		})
	}
	if processEnded(b, 12345, "/state/session with spaces") {
		t.Fatal("ambiguous path rendering proves an end")
	}
	dir := t.TempDir()
	for _, pid := range []string{"", "1", "not a PID"} {
		if err := os.WriteFile(filepath.Join(dir, HostPIDFile), []byte(pid), 0o600); err != nil {
			t.Fatal(err)
		}
		if ProcessEnded(dir) {
			t.Fatalf("invalid PID %q proves an end", pid)
		}
	}
}

// A healthy host remains possibly live even when its socket cannot be
// reached. Inspect real ps output on each CI OS, without changing a clock.
func TestLiveHostWithoutSocketIgnoresPIDFileTimes(t *testing.T) {
	dir := startHost(t, Spec{Argv: self("echo"), Env: []string{}})
	checkLiveHostWithoutSocket(t, dir)
}

func TestLiveHostWithoutSocketWaitsForCommandPID(t *testing.T) {
	dir := startHost(t, Spec{Argv: self("echo"), Env: []string{}})
	path := filepath.Join(dir, PIDFile)
	waitFor(t, "the original command PID", func() bool { _, ok := proctest.PID(path); return ok })
	// Replay the publication boundary without relying on scheduler timing:
	// the first ownership read gets no PID, then the host's original record
	// (including its timestamp) becomes available for subsequent reads.
	saved := path + ".saved"
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		os.Rename(saved, path)
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			done <- err
			return
		}
		err = os.Rename(saved, path)
		f.Close() // the first reader sees EOF, never a made-up PID
		done <- err
	}()
	t.Cleanup(func() {
		// Also release the writer if an earlier assertion failed, before
		// startHost's cleanup reads this fixture's PID file.
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			defer f.Close()
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("timed out releasing the fixture PID publisher")
		}
		if err := os.Rename(saved, path); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
	})
	checkLiveHostWithoutSocket(t, dir)
}

func checkLiveHostWithoutSocket(t *testing.T, dir string) {
	t.Helper()
	// Start returns when the socket listens, before command.pid is
	// necessarily published. Kill deliberately does nothing without that
	// ownership proof, so wait for it before making the socket unreachable.
	waitFor(t, "the fixture command's PID", func() bool {
		_, ok := proctest.PID(filepath.Join(dir, PIDFile))
		return ok
	})
	path := filepath.Join(dir, HostPIDFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chtimes(path, info.ModTime(), info.ModTime())
	if err := os.Remove(SocketPath(dir)); err != nil {
		t.Fatal(err)
	}
	for _, when := range []time.Time{time.Unix(1, 0), time.Now().Add(time.Hour)} {
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		if ProcessEnded(dir) {
			t.Fatalf("live host looks ended with PID-file time %v", when)
		}
	}
	// With no socket, end only this fixture's command by its owned group;
	// its host can then record the end and exit normally before cleanup.
	proctest.Kill(filepath.Join(dir, PIDFile))
	waitFor(t, "the fixture host's end", func() bool {
		_, ok, err := ReadStatus(dir)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	})
}
