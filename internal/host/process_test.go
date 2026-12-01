package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Identity must survive daemon restarts and clock/file-time changes. Native
// birth identity also distinguishes another process with identical argv;
// legacy hosts retain a conservative argv fallback until their next start.
func TestProcessIdentityIgnoresFileTimes(t *testing.T) {
	dir := startHost(t, Spec{Argv: self("echo"), Process: "caller-supplied", Env: []string{}})
	defer Stop(dir, time.Second, time.Second)
	spec, ok, err := ReadSpec(dir)
	if err != nil || !ok || !validProcessIdentity(spec.Process) {
		t.Fatalf("recorded identity: %+v, %v, %v", spec, ok, err)
	}
	path := filepath.Join(dir, HostPIDFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chtimes(path, info.ModTime(), info.ModTime())
	for _, when := range []time.Time{time.Unix(1, 0), time.Now().Add(time.Hour)} {
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		if ProcessEnded(dir) {
			t.Fatalf("live host looks ended after changing PID-file time to %v", when)
		}
	}
	writeSpec := func(s Spec) {
		t.Helper()
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, SpecFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	defer writeSpec(spec)
	for _, process := range []string{"", "malformed"} {
		s := spec
		s.Process = process
		writeSpec(s)
		if ProcessEnded(dir) {
			t.Fatalf("live legacy/unknown host looks ended with identity %q", process)
		}
	}
	// Simulate a PID reused in another boot, with the same final argv.
	s := spec
	f := strings.Split(s.Process, ":")
	if f[0][0] == '0' {
		f[0] = "1" + f[0][1:]
	} else {
		f[0] = "0" + f[0][1:]
	}
	s.Process = strings.Join(f, ":")
	writeSpec(s)
	if !ProcessEnded(dir) {
		t.Fatal("a different boot identity looks like the original host")
	}
}

func TestProcessArgsMatchActualArgv(t *testing.T) {
	got, err := processArgs(os.Getpid())
	if err != nil || !reflect.DeepEqual(got, os.Args) {
		t.Fatalf("process args: %q, %v; want %q", got, err, os.Args)
	}
}

func TestIncompleteProcessArgsStayUnknown(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("no terminator"), []byte("first\x00partial")} {
		if _, err := splitArgs(b, -1); err == nil {
			t.Fatalf("incomplete Linux argv accepted: %q", b)
		}
	}
	if _, err := splitArgs([]byte("first\x00"), 2); err == nil {
		t.Fatal("incomplete macOS argv accepted")
	}
}
