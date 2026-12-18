package host

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Recorded output of real agents stands for a session's records: a
// terminal agent's raw screen and a pipe agent's stdout lines.
const (
	recordedTerminal = "../agent/claudecode/testdata/2.1.341/trust/terminal.raw"
	recordedEvents   = "../agent/codex/testdata/0.173.0/supervisor_astra_verified/wire.jsonl"
)

// recordedSession writes a state directory holding recorded records, and
// returns it with their contents by name.
func recordedSession(t *testing.T) (string, map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	want := map[string][]byte{}
	for name, src := range map[string]string{TerminalLog: recordedTerminal, EventsFile: recordedEvents} {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
		want[name] = b
	}
	// What is not a kept record is left as it is.
	if err := os.WriteFile(filepath.Join(dir, StderrLog), []byte("stderr"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, want
}

// listing is the names in dir.
func listing(t *testing.T, dir string) map[string]bool {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, e := range es {
		out[e.Name()] = true
	}
	return out
}

func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func gunzipFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := readCompressed(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Compressed, the records are only in their .gz form, and every reader
// reads them as they were; expanded, they are back byte for byte.
func TestCompressKeptAndReadIt(t *testing.T) {
	dir, want := recordedSession(t)
	if err := CompressKept(dir); err != nil {
		t.Fatal(err)
	}
	names := listing(t, dir)
	for name, b := range want {
		if names[name] || !names[name+CompressedSuffix] || names[name+CompressedSuffix+PartSuffix] {
			t.Fatalf("after compression the directory holds %v", names)
		}
		got, err := ReadKept(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("%s read back: %d bytes, err %v; want %d bytes", name, len(got), err, len(b))
		}
	}
	if !names[StderrLog] {
		t.Fatalf("%s was not kept: %v", StderrLog, names)
	}
	if got := KeptTerminal(dir); !bytes.Equal(got, want[TerminalLog]) {
		t.Fatalf("KeptTerminal read %d bytes, want %d", len(got), len(want[TerminalLog]))
	}
	if got, end := keptSince(dir, 10); !bytes.Equal(got, want[TerminalLog][10:]) || end != uint64(len(want[TerminalLog])) {
		t.Fatalf("keptSince read %d bytes to %d", len(got), end)
	}
	if got, end := PipeSince(dir, 0); !bytes.Equal(got, want[TerminalLog]) || end != uint64(len(want[TerminalLog])) {
		t.Fatalf("PipeSince read %d bytes to %d", len(got), end)
	}

	if err := ExpandKept(dir); err != nil {
		t.Fatal(err)
	}
	names = listing(t, dir)
	for name, b := range want {
		if names[name+CompressedSuffix] {
			t.Fatalf("after expansion the directory holds %v", names)
		}
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("%s expanded: %d bytes, err %v; want %d bytes", name, len(got), err, len(b))
		}
	}
}

// A crash after the .gz was renamed into place and before the original was
// removed leaves both: the next compression writes the .gz again from the
// original, which counts, and removes the original. A part a crash left
// half written is cleared. Nothing is lost.
func TestCompressKeptFinishesWhatACrashLeft(t *testing.T) {
	dir, want := recordedSession(t)
	events := filepath.Join(dir, EventsFile)
	terminal := filepath.Join(dir, TerminalLog)
	// The events' .gz is whole but older: a reopen appended after it.
	os.WriteFile(events+CompressedSuffix, gz(t, want[EventsFile][:100]), 0o600)
	// The terminal's .gz was being written when the crash came.
	os.WriteFile(terminal+CompressedSuffix+PartSuffix, gz(t, want[TerminalLog])[:20], 0o600)

	if err := CompressKept(dir); err != nil {
		t.Fatal(err)
	}
	names := listing(t, dir)
	for name, b := range want {
		if names[name] || names[name+CompressedSuffix+PartSuffix] {
			t.Fatalf("after compression the directory holds %v", names)
		}
		if got := gunzipFile(t, filepath.Join(dir, name+CompressedSuffix)); !bytes.Equal(got, b) {
			t.Fatalf("%s.gz holds %d bytes, want %d", name, len(got), len(b))
		}
	}
}

// A crash in an expansion after the original was renamed into place leaves
// both, as does one in a compression: the original counts, and the .gz is
// removed.
func TestExpandKeptFinishesWhatACrashLeft(t *testing.T) {
	dir, want := recordedSession(t)
	events := filepath.Join(dir, EventsFile)
	os.WriteFile(events+CompressedSuffix, gz(t, want[EventsFile]), 0o600)
	os.WriteFile(events+PartSuffix, []byte("half"), 0o600)
	if err := ExpandKept(dir); err != nil {
		t.Fatal(err)
	}
	names := listing(t, dir)
	if names[EventsFile+CompressedSuffix] || names[EventsFile+PartSuffix] {
		t.Fatalf("after expansion the directory holds %v", names)
	}
	if got, _ := os.ReadFile(events); !bytes.Equal(got, want[EventsFile]) {
		t.Fatalf("%s holds %d bytes, want %d", EventsFile, len(got), len(want[EventsFile]))
	}
}

// Records compressed already are not touched by another compression: the
// same file, unchanged. A state directory with no records is no error.
func TestCompressKeptAgainIsNoOp(t *testing.T) {
	dir, _ := recordedSession(t)
	if err := CompressKept(dir); err != nil {
		t.Fatal(err)
	}
	type id struct {
		ino   uint64
		mtime int64
		data  string
	}
	identity := func() map[string]id {
		out := map[string]id{}
		for _, name := range KeptRecords {
			p := filepath.Join(dir, name+CompressedSuffix)
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(p)
			out[name] = id{uint64(st.Sys().(*syscall.Stat_t).Ino), st.ModTime().UnixNano(), string(b)}
		}
		return out
	}
	before := identity()
	if err := CompressKept(dir); err != nil {
		t.Fatal(err)
	}
	after := identity()
	for name := range before {
		if before[name] != after[name] {
			t.Fatalf("%s.gz changed on a second compression", name)
		}
	}
	if err := CompressKept(t.TempDir()); err != nil {
		t.Fatalf("a state directory with no records: %v", err)
	}
}

// A record that is neither there nor compressed reads as missing.
func TestReadKeptMissing(t *testing.T) {
	if _, err := ReadKept(filepath.Join(t.TempDir(), TerminalLog)); !os.IsNotExist(err) {
		t.Fatalf("err %v, want not exist", err)
	}
}
