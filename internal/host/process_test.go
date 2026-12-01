package host

import (
	"bytes"
	"os"
	"path/filepath"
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
	waitFor(t, "the fixture host's end", func() bool { _, ok, _ := ReadStatus(dir); return ok })
}
