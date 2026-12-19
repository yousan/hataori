package reviewauthor

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

func TestCompetingOwnerCommandsDoNotWriteOrReplaceDatabase(t *testing.T) {
	root, _ := sourceFixture(t)
	path := filepath.Join(root, store.File)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	release, err := Lock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if second, err := Lock(root); err != ErrBusy {
		if second != nil {
			second()
		}
		t.Fatalf("second reconciliation acquired lock: %v", err)
	}
	release()
	third, err := Lock(root)
	if err != nil {
		t.Fatal(err)
	}
	third()
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("locking changed database")
	}
}
