package attachments

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func sendArea(t *testing.T, m *Manager, sid int64) (rows int, entries []string) {
	t.Helper()
	if err := m.Store.DB.QueryRow(`SELECT count(*) FROM input_attachments WHERE session_id=?`, sid).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadDir(filepath.Join(m.Root, "state", "sessions", "2", "attachments"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range list {
		entries = append(entries, e.Name())
	}
	return rows, entries
}

func sendFixture(t *testing.T) (*Manager, []control.IncomingFile) {
	t.Helper()
	m, _ := fixture(t)
	if _, err := m.Store.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',0,0)`); err != nil {
		t.Fatal(err)
	}
	refs, _, release, err := m.Prepare(context.Background(), 1, "snapshot", []LocalFile{{Name: "a.md", Data: []byte("first")}, {Name: "b.md", Data: []byte("second")}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	dir := filepath.Join(m.Root, "state", "sessions", "2", "attachments")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "foreign"), []byte("not recorded"), 0600); err != nil {
		t.Fatal(err)
	}
	return m, refs
}

func TestRefusedSendRemovesOnlyItsOwnCopies(t *testing.T) {
	m, refs := sendFixture(t)
	ctx := context.Background()
	files, done, err := m.ResolveSend(ctx, 2, "", "refused", refs)
	if err != nil || len(files) != 2 {
		t.Fatalf("resolve: %+v %v", files, err)
	}
	// A resolution of the same message reuses the copies: they stay until
	// neither is refused, and one taken input keeps them.
	_, again, err := m.ResolveSend(ctx, 2, "", "refused", refs)
	if err != nil {
		t.Fatal(err)
	}
	done(false)
	if _, err := os.Stat(files[0].Path); err != nil {
		t.Fatalf("a copy another resolution holds was removed: %v", err)
	}
	again(false)
	rows, entries := sendArea(t, m, 2)
	if rows != 0 || len(entries) != 1 || entries[0] != "foreign" {
		t.Fatalf("refused send left rows %d, entries %v", rows, entries)
	}

	files, done, err = m.ResolveSend(ctx, 2, "", "taken", refs)
	if err != nil {
		t.Fatal(err)
	}
	_, again, err = m.ResolveSend(ctx, 2, "", "taken", refs)
	if err != nil {
		t.Fatal(err)
	}
	done(true)
	again(false)
	if rows, _ := sendArea(t, m, 2); rows != 3 {
		t.Fatalf("a taken input lost its copies: rows %d", rows)
	}
	for _, f := range files {
		if _, err := os.Stat(f.Path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRefusedSendKeepsChangedCopy(t *testing.T) {
	m, refs := sendFixture(t)
	files, done, err := m.ResolveSend(context.Background(), 2, "", "changed", refs)
	if err != nil {
		t.Fatal(err)
	}
	// The name now holds a different file: it is not the copy the row records.
	if err := os.Remove(files[1].Path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[1].Path, []byte("someone's work"), 0600); err != nil {
		t.Fatal(err)
	}
	done(false)
	b, err := os.ReadFile(files[1].Path)
	if err != nil || string(b) != "someone's work" {
		t.Fatalf("a changed file was removed: %q %v", b, err)
	}
	if _, err := os.Stat(files[0].Path); !os.IsNotExist(err) {
		t.Fatalf("the unchanged copy stayed: %v", err)
	}
	var kept int
	if err := m.Store.DB.QueryRow(`SELECT count(*) FROM input_attachments WHERE session_id=2 AND message='changed' AND ordinal=1`).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("the row of the changed file was removed: %d %v", kept, err)
	}
}
