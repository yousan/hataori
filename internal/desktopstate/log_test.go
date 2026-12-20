package desktopstate

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/nativehttp"
)

// Writing far past the limit keeps the current file and its one previous
// generation within the limit, and keeps the newest output.
func TestLogStaysWithinItsLimit(t *testing.T) {
	t.Parallel()
	root := rootFixture(t)
	s, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.OpenLog("probe.log"); err != nil { // creates state/log privately
		t.Fatal(err)
	}
	dir, err := nativehttp.OpenPrivateDir(s.state, "log", false)
	if err != nil {
		t.Fatal(err)
	}
	const limit = 100
	l, err := openLog(dir, "daemon.log", limit)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	line := []byte("0123456789abcdefghi\n") // 20 bytes
	for i := 0; i < 1000; i++ {
		if n, err := l.Write(line); n != len(line) || err != nil {
			t.Fatalf("write reported %d, %v", n, err)
		}
	}
	huge := bytes.Repeat([]byte("x"), 10*limit)
	huge[len(huge)-1] = 'Z'
	if n, err := l.Write(huge); n != len(huge) || err != nil {
		t.Fatalf("oversized write reported %d, %v", n, err)
	}
	logDir := filepath.Join(root, "state", "log")
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > limit {
			t.Errorf("%s grew to %d bytes, past its %d-byte limit", entry.Name(), info.Size(), limit)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, not private", entry.Name(), info.Mode().Perm())
		}
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	if len(entries) != 3 || !names["daemon.log"] || !names["daemon.log.1"] || !names["probe.log"] {
		t.Fatalf("unexpected log files: %v", names)
	}
	current, err := os.ReadFile(filepath.Join(logDir, "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(current) == 0 || current[len(current)-1] != 'Z' {
		t.Fatal("the newest output was not kept")
	}
	info, err := os.Stat(logDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("state/log is %v, not private", info.Mode().Perm())
	}
}
