package golden

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFrozenArchiveWritePreservesMessages(t *testing.T) {
	messages, err := Read("../testdata/protocol/4.21.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new.jsonl")
	if err := Write(path, messages); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil || !reflect.DeepEqual(got, messages) {
		t.Fatalf("message names or bytes changed: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, nil); !os.IsExist(err) {
		t.Fatalf("overwriting a frozen archive: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("frozen archive was changed: %v", err)
	}
	other := filepath.Join(t.TempDir(), "same.jsonl")
	if err := Write(other, messages); err != nil {
		t.Fatal(err)
	}
	repeated, err := os.ReadFile(other)
	if err != nil || !bytes.Equal(before, repeated) {
		t.Fatalf("archive writing is not deterministic: %v", err)
	}
}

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
