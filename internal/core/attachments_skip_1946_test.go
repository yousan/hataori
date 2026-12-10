package core

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/control"
)

const retainedCopy = "another scope's retained work"

// occupyNextSession puts one entry in the attachment area of the number the
// next inserted session would get, and returns that number and the entry.
func occupyNextSession(t *testing.T, f *fixture) (int64, string) {
	t.Helper()
	var next int64
	if err := f.core.Store.DB.QueryRow(`SELECT coalesce(max(id), 0) + 1 FROM sessions`).Scan(&next); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.root, "state", "sessions", strconv.FormatInt(next, 10), "attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "unknown")
	if err := os.WriteFile(path, []byte(retainedCopy), 0o600); err != nil {
		t.Fatal(err)
	}
	return next, path
}

func unchangedEntry(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("attachment area changed: %v %v", entries, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != retainedCopy {
		t.Fatalf("retained entry changed: %q %v", b, err)
	}
}

// A take-in does not give its session a number whose attachment area holds
// state another scope left (#1508, #1946).
func TestTakeInSkipsOccupiedAttachmentNumber(t *testing.T) {
	ctx := context.Background()
	f, _, owner := takeInFixture(t)
	f.core.Attachments = &attachments.Manager{Root: f.root, Store: f.core.Store}
	occupied, path := occupyNextSession(t, f)
	id, err := owner.TakeIn(ctx, control.TakeInRequest{Window: takeWindow, Scope: "s", Key: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.core.current(ctx, f.core.Store.DB, id)
	if err != nil || sid == occupied {
		t.Fatalf("take-in session %d, occupied %d: %v", sid, occupied, err)
	}
	unchangedEntry(t, path)
}

// The session that replaces one blocked at its start, once its files are
// trusted, does not get a number whose attachment area holds state another
// scope left (#1508, #1946).
func TestTrustReplacementSkipsOccupiedAttachmentNumber(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "new"})
	f.core.Attachments = &attachments.Manager{Root: f.root, Store: f.core.Store}
	id, sid := f.blocked(t, "t1", ".mcp.json")
	occupied, path := occupyNextSession(t, f)
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all | control.OpTrust})
	if err := owner.Trust(ctx, id, sid, []string{".mcp.json"}); err != nil {
		t.Fatal(err)
	}
	nsid, _, err := f.core.current(ctx, f.core.Store.DB, id)
	if err != nil || nsid == sid || nsid == occupied {
		t.Fatalf("replacement session %d (old %d, occupied %d): %v", nsid, sid, occupied, err)
	}
	unchangedEntry(t, path)
}
