package attachments

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// The storage branches of resolve, which reason_code_test.go does not reach,
// each emit their own skip code (#2953). save_failed is in
// save_failed_test.go.

// attachmentDir is the attachment area resolve opens for session 1.
func attachmentDir(m *Manager) string {
	return filepath.Join(m.Root, "state", "sessions", "1", "attachments")
}

func expectSkip(t *testing.T, out []control.InputFile, reason, code string) {
	t.Helper()
	if len(out) != 1 || out[0].Path != "" || out[0].Reason != reason || out[0].ReasonCode != code {
		t.Fatalf("got %+v, want one skipped file with reason %q code %q", out, reason, code)
	}
}

// When the attachment directory cannot be opened as a directory, the file is
// skipped as storage_unavailable before anything is fetched.
func TestSkipStorageUnavailableWhenDirectoryCannotBeResolved2953(t *testing.T) {
	m, s := fixture(t)
	s.files["text"] = []byte("valid text")
	dir := attachmentDir(m)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := resolve(t, m, "unavailable", control.IncomingFile{Name: "notes.txt", URL: "text"})
	expectSkip(t, out, "attachment storage is unavailable", control.SkipStorageUnavailable)
	if len(s.calls) != 0 {
		t.Fatalf("fetched with no storage: %v", s.calls)
	}
}

// When the attachment directory cannot be measured, the file is skipped as
// storage_prepare: an area with more entries than used counts is refused.
func TestSkipStoragePrepareWhenDirectoryCannotBeMeasured2953(t *testing.T) {
	m, s := fixture(t)
	s.files["text"] = []byte("valid text")
	dir := attachmentDir(m)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= 10000; i++ {
		f, err := os.Create(filepath.Join(dir, "e"+strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	out := resolve(t, m, "unmeasured", control.IncomingFile{Name: "notes.txt", URL: "text"})
	expectSkip(t, out, "attachment storage cannot be measured or prepared", control.SkipStoragePrepare)
}

// When the attachment directory cannot be written, the file is skipped as
// create_failed and nothing is left in the directory.
func TestSkipCreateFailedWhenDirectoryIsNotWritable2953(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions are not enforced on Windows")
	}
	m, s := fixture(t)
	s.files["text"] = []byte("valid text")
	dir := attachmentDir(m)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	// Root, a process allowed to override permissions, or a file system
	// that ignores mode bits can still create files here.
	if probe, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		probe.Close()
		os.Remove(probe.Name())
		t.Skip("directory permissions are not enforced for this process")
	}
	out := resolve(t, m, "unwritable", control.IncomingFile{Name: "notes.txt", URL: "text"})
	expectSkip(t, out, "a new attachment file could not be created", control.SkipCreateFailed)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("unwritable directory changed: %v %v", entries, err)
	}
}
