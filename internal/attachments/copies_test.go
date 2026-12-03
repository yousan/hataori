package attachments

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestPreparedCopiesSurviveRestartAndRefuseTampering(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	refs, metadata, err := m.Prepare(ctx, 1, "snapshot", []LocalFile{{Name: "notes/brief.md", Data: []byte("original")}})
	if err != nil {
		t.Fatal(err)
	}
	fresh := &Manager{Root: m.Root, Store: m.Store}
	files, err := fresh.Resolve(ctx, 1, "", "delivery", refs)
	if err != nil || len(files) != 1 || files[0].SHA256 != hash([]byte("original")) || files[0].Size != 8 {
		t.Fatalf("restored copy: %+v %v", files, err)
	}
	// The same key cannot silently select different files or bytes.
	if _, _, err := fresh.Prepare(ctx, 1, "snapshot", []LocalFile{{Name: "changed", Data: []byte("changed")}}); err == nil {
		t.Fatal("changed request reused a key")
	}
	_, again, err := fresh.Prepare(ctx, 1, "same-files-new-key", []LocalFile{{Name: "notes/brief.md", Data: []byte("original")}})
	if err != nil || again[0].Path != metadata[0].Path {
		t.Fatalf("identical snapshots were duplicated: %+v %v", again, err)
	}
	if err := os.Chmod(metadata[0].Path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Resolve(ctx, 1, "", "writable", refs); err == nil {
		t.Fatal("writable source accepted")
	}
	if err := os.WriteFile(metadata[0].Path, []byte("tampered"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(metadata[0].Path, 0400); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Resolve(ctx, 1, "", "tampered", refs); err == nil {
		t.Fatal("changed source accepted")
	}
}

func TestPreparedCopiesFailClosedOnStorageAndInvalidReference(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	refs, _, err := m.Prepare(ctx, 1, "snapshot", []LocalFile{{Name: "brief.md", Data: []byte("original")}})
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]control.IncomingFile(nil), refs...)
	bad[0].Name = "other"
	if _, err := m.Resolve(ctx, 1, "", "wrong-name", bad); err == nil {
		t.Fatal("reference name substitution accepted")
	}
	missing := &Manager{Root: filepath.Join(m.Root, "missing"), Store: m.Store}
	if _, err := missing.Resolve(ctx, 1, "", "unavailable", refs); err == nil {
		t.Fatal("unavailable storage skipped required copies")
	}
	m.sessionLimit = 1
	if _, _, err := m.Prepare(ctx, 1, "full", []LocalFile{{Name: "brief.md", Data: []byte("more")}}); err == nil {
		t.Fatal("storage cap did not refuse")
	}
	if _, err := os.Stat(filepath.Join(m.Root, "state", "sessions", "1", "attachments", filename(refs[0].Copy.Message, 0, "brief.md"))); err != nil {
		t.Fatal("unconfirmed snapshot was pruned", err)
	}
}

func TestCopyTargetKeyCannotReuseAnotherOriginsPartialReceipt(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	for _, sid := range []int{2, 3} {
		if _, err := m.Store.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(?,1,'fake','idle',0,0)`, sid); err != nil {
			t.Fatal(err)
		}
	}
	first, _, err := m.Prepare(ctx, 1, "source-key", []LocalFile{{Name: "brief.md", Data: []byte("first")}})
	if err != nil {
		t.Fatal(err)
	}
	// The files were saved, but the caller's accepting transaction failed.
	old, err := m.Resolve(ctx, 3, "", "send-key", first)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := m.Prepare(ctx, 2, "source-key", []LocalFile{{Name: "brief.md", Data: []byte("other")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Resolve(ctx, 3, "", "send-key", other); err == nil {
		t.Fatal("another origin reused a target receipt with different bytes")
	}
	longer := append(append([]control.IncomingFile(nil), first...), other...)
	if _, err := m.Resolve(ctx, 3, "", "send-key", longer); err == nil {
		t.Fatal("target key accepted a changed file count")
	}
	again, err := m.Resolve(ctx, 3, "", "send-key", first)
	if err != nil || len(again) != 1 || again[0].Path != old[0].Path || again[0].SHA256 != hash([]byte("first")) {
		t.Fatalf("original receipt did not survive: %+v %v", again, err)
	}
}
