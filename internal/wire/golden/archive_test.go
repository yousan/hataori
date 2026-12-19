package golden

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDuplicateMessageIsRefused(t *testing.T) {
	b, err := os.ReadFile("../testdata/protocol/4.21.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	first, _, ok := bytes.Cut(b, []byte{'\n'})
	if !ok {
		t.Fatal("archive has no first record")
	}
	path := filepath.Join(t.TempDir(), "duplicate.jsonl")
	if err := os.WriteFile(path, append(b, append(first, '\n')...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Fatal("duplicate message silently replaced the original")
	}
}
