//go:build linux || darwin

package attachments

import (
	"bytes"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

const saveFailedChild = "HATAORI_TEST_SAVE_FAILED_CHILD"

// When the copy of a newly created file cannot be written in full, the file is
// skipped as save_failed (#2953). A file size limit below the attachment's
// size makes the write fail; the limit holds for the whole process, so the
// test runs in a child of the test binary. Go ignores the SIGXFSZ it causes.
func TestSkipSaveFailedWhenCopyCannotBeWritten2953(t *testing.T) {
	if os.Getenv(saveFailedChild) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSkipSaveFailedWhenCopyCannotBeWritten2953$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), saveFailedChild+"=1")
		out, err := cmd.CombinedOutput()
		switch {
		case err == nil && bytes.Contains(out, []byte("--- SKIP:")):
			t.Skipf("child skipped:\n%s", out)
		case err != nil || !bytes.Contains(out, []byte("--- PASS:")):
			t.Fatalf("child: %v\n%s", err, out)
		}
		return
	}
	m, s := fixture(t)
	// Plain text larger than the limit, within the file byte limit. The store
	// stays far below the limit.
	const limit = 4 << 20
	s.files["text"] = bytes.Repeat([]byte("x"), limit+1<<20)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit}); err != nil {
		t.Skipf("file size limit cannot be set: %v", err)
	}
	out := resolve(t, m, "unsaved", control.IncomingFile{Name: "notes.txt", URL: "text"})
	expectSkip(t, out, "the attachment copy could not be saved", control.SkipSaveFailed)
}
