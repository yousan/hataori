package attachments

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// Each skipping branch sets its own code beside its unchanged English reason;
// a copied file has neither.
func TestSkipReasonCodesAtTheirBranches2292(t *testing.T) {
	m, s := fixture(t)
	s.files["text"] = []byte("valid text")
	s.files["large"] = bytes.Repeat([]byte("x"), FileLimit+1024)
	s.files["full"] = bytes.Repeat([]byte("x"), FileLimit)
	s.files["fake-image"] = []byte("this is not an image")
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	w.Create("x")
	w.Close()
	s.files["zip"] = z.Bytes()
	for _, c := range []struct{ url, name, reason, code string }{
		{"text", "notes.txt", "", ""},
		{"large", "x", "file byte limit (8 MB)", control.SkipFileLimit},
		{"zip", "archive.txt", "unsupported file type", control.SkipUnsupportedType},
		{"fake-image", "image.png", "file type does not match its name", control.SkipTypeMismatch},
		{"failed", "x", "not fetched", control.SkipNotFetched},
	} {
		out := resolve(t, m, c.url, control.IncomingFile{Name: c.name, URL: c.url})
		if out[0].Reason != c.reason || out[0].ReasonCode != c.code || (c.code == "") == (out[0].Path == "") {
			t.Errorf("%s: %+v, want reason %q code %q", c.url, out[0], c.reason, c.code)
		}
	}
	files := make([]control.IncomingFile, CountLimit+1)
	for i := range files {
		files[i] = control.IncomingFile{Name: "x", URL: "text"}
	}
	out := resolve(t, m, "count", files...)
	if out[0].ReasonCode != "" || out[CountLimit].Reason != "too many files (limit 10)" || out[CountLimit].ReasonCode != control.SkipCountLimit {
		t.Errorf("count limit: %+v", out[CountLimit])
	}
	full := []control.IncomingFile{{Name: "1", URL: "full"}, {Name: "2", URL: "full"}, {Name: "3", URL: "full"}, {Name: "4", URL: "full"}}
	out = resolve(t, m, "bytes", full...)
	for _, f := range out[2:] {
		if f.Reason != "message byte limit (20 MB)" || f.ReasonCode != control.SkipMessageLimit {
			t.Errorf("message limit: %+v", f)
		}
	}
	if out, err := m.Resolve(context.Background(), 1, "chat", "", files[:1]); err != nil || out[0].Reason != "attachment message identity is missing" || out[0].ReasonCode != control.SkipIdentityMissing {
		t.Errorf("missing identity: %+v %v", out, err)
	}
	reader := &Manager{Root: m.Root, Store: m.Store}
	if out := resolve(t, reader, "no reader", files[0]); out[0].Reason != "the chat service cannot fetch attachments" || out[0].ReasonCode != control.SkipCannotFetch {
		t.Errorf("no reader: %+v", out[0])
	}
	m.sessionLimit = 4
	if out := resolve(t, m, "no room", files[0]); out[0].Reason != "session storage limit (100 MB), no safe copy to remove" || out[0].ReasonCode != control.SkipSessionLimit {
		t.Errorf("no room: %+v", out[0])
	}
}

// Codes written to the ledger come back after the store is closed and opened
// again, for a skip, an expired copy and a changed copy. A row recorded before
// codes keeps its text and gets no code.
func TestSkipReasonCodesSurviveReopen2292(t *testing.T) {
	ctx := context.Background()
	m, s := fixture(t)
	m.sessionLimit = 8
	s.files["text"] = []byte("1234")
	text := control.IncomingFile{Name: "x", URL: "text"}
	old := resolve(t, m, "old", text)
	changed := resolve(t, m, "changed", text)
	if err := m.Store.Update(ctx, func(tx *store.Tx) error { return GivenTx(ctx, tx, 1, old) }); err != nil {
		t.Fatal(err)
	}
	// The next copy prunes the delivered one: it expires.
	if out := resolve(t, m, "new", text); out[0].Path == "" {
		t.Fatalf("no room made: %+v", out)
	}
	if err := os.WriteFile(changed[0].Path, []byte("work"), 0600); err != nil {
		t.Fatal(err)
	}
	resolve(t, m, "skipped", control.IncomingFile{Name: "x", URL: "missing"})
	if _, err := m.Store.DB.Exec(`INSERT INTO input_attachments(session_id,message,ordinal,name,reason) VALUES(1,'legacy',0,'x','copy expired at session storage limit')`); err != nil {
		t.Fatal(err)
	}
	if err := m.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, m.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	next := &Manager{Root: m.Root, Store: st, Driver: m.Driver}
	calls := len(s.calls)
	for _, c := range []struct{ key, reason, code string }{
		{"old", "copy expired at session storage limit", control.SkipCopyExpired},
		{"changed", "the saved copy changed or is unavailable", control.SkipCopyChanged},
		{"skipped", "not fetched", control.SkipNotFetched},
		{"legacy", "copy expired at session storage limit", ""},
	} {
		out := resolve(t, next, c.key, text)
		if out[0].Path != "" || out[0].Reason != c.reason || out[0].ReasonCode != c.code {
			t.Errorf("%s after reopen: %+v, want reason %q code %q", c.key, out[0], c.reason, c.code)
		}
	}
	if len(s.calls) != calls {
		t.Fatal("a recorded attachment was fetched again")
	}
	b, err := os.ReadFile(filepath.Clean(changed[0].Path))
	if err != nil || string(b) != "work" {
		t.Fatalf("changed copy lost: %q %v", b, err)
	}
}
