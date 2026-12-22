package attachments

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestPreparedCopiesSurviveRestartAndRefuseTampering(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	refs, metadata, _, err := m.Prepare(ctx, 1, "snapshot", []LocalFile{{Name: "notes/brief.md", Data: []byte("original")}})
	if err != nil {
		t.Fatal(err)
	}
	fresh := &Manager{Root: m.Root, Store: m.Store}
	files, err := fresh.Resolve(ctx, 1, "", "delivery", refs)
	if err != nil || len(files) != 1 || files[0].SHA256 != hash([]byte("original")) || files[0].Size != 8 {
		t.Fatalf("restored copy: %+v %v", files, err)
	}
	// The same key cannot silently select different files or bytes.
	if _, _, _, err := fresh.Prepare(ctx, 1, "snapshot", []LocalFile{{Name: "changed", Data: []byte("changed")}}); err == nil {
		t.Fatal("changed request reused a key")
	}
	_, again, _, err := fresh.Prepare(ctx, 1, "same-files-new-key", []LocalFile{{Name: "notes/brief.md", Data: []byte("original")}})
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
	refs, _, _, err := m.Prepare(ctx, 1, "snapshot", []LocalFile{{Name: "brief.md", Data: []byte("original")}})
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
	if _, _, _, err := m.Prepare(ctx, 1, "full", []LocalFile{{Name: "brief.md", Data: []byte("more")}}); err == nil {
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
	first, _, _, err := m.Prepare(ctx, 1, "source-key", []LocalFile{{Name: "brief.md", Data: []byte("first")}})
	if err != nil {
		t.Fatal(err)
	}
	// The files were saved, but the caller's accepting transaction failed.
	old, err := m.Resolve(ctx, 3, "", "send-key", first)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _, err := m.Prepare(ctx, 2, "source-key", []LocalFile{{Name: "brief.md", Data: []byte("other")}})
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

// handoff prepares files on session 1 and delivers them to session 2, as a
// supervisor's send to its worker does.
func handoff(t *testing.T, m *Manager, key, name string, data []byte) error {
	t.Helper()
	ctx := context.Background()
	refs, _, release, err := m.Prepare(ctx, 1, "scope-files:"+key, []LocalFile{{Name: name, Data: data}})
	if err != nil {
		return err
	}
	defer release()
	files, err := m.Resolve(ctx, 2, "", "send-"+key, refs)
	if err != nil {
		return err
	}
	return m.Store.Update(ctx, func(tx *store.Tx) error { return GivenTx(ctx, tx, 2, files) })
}

func TestDeliveredSnapshotsAreReclaimed1898(t *testing.T) {
	m, _ := fixture(t)
	if _, err := m.Store.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',0,0)`); err != nil {
		t.Fatal(err)
	}
	m.sessionLimit = 1000
	m.Referenced = func(context.Context, string) (bool, error) { return false, nil }
	handed := 0
	for i := range 8 {
		data := []byte(strings.Repeat(string(rune('a'+i)), 300))
		if err := handoff(t, m, fmt.Sprint("send", i), fmt.Sprint("brief", i, ".md"), data); err != nil {
			t.Fatalf("handoff %d after %d bytes: %v", i, handed, err)
		}
		handed += len(data)
	}
	if handed <= int(m.sessionLimit) {
		t.Fatal("the handoffs did not exceed the limit")
	}
	// A reclaimed snapshot leaves no row behind: the same files are copied anew.
	if err := handoff(t, m, "again", "brief0.md", []byte(strings.Repeat("a", 300))); err != nil {
		t.Fatal("files of a reclaimed snapshot handed over again:", err)
	}
}

func TestReferencedOrInFlightSnapshotsAreKept1898(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	m.sessionLimit = 1000
	keep := map[string]bool{}
	m.Referenced = func(_ context.Context, key string) (bool, error) { return keep[key], nil }
	prepare := func(key string, fill byte) ([]control.IncomingFile, func(), error) {
		refs, _, release, err := m.Prepare(ctx, 1, key, []LocalFile{{Name: key + ".md", Data: bytes.Repeat([]byte{fill}, 400)}})
		return refs, release, err
	}
	proposed, release, err := prepare("proposed", 'p')
	if err != nil {
		t.Fatal(err)
	}
	release()
	keep[proposed[0].Copy.Message] = true         // a pending proposal names it
	inFlight, _, err := prepare("in-flight", 'f') // not released yet
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = prepare("refused", 'r')
	var full *FullError
	if !errors.As(err, &full) || !full.Origin || !strings.Contains(err.Error(), "storage limit") {
		t.Fatalf("refusal does not name the storage limit: %v", err)
	}
	for _, refs := range [][]control.IncomingFile{proposed, inFlight} {
		if _, err := os.Stat(filepath.Join(m.Root, "state", "sessions", "1", "attachments", filename(refs[0].Copy.Message, 0, refs[0].Name))); err != nil {
			t.Fatal("a snapshot still needed was reclaimed:", err)
		}
	}
}
