package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// A synthetic sign-in link and device code, unique to each run, reach the
// owner through posts and edits of the fake driver and nothing durable: no
// byte of the store's database or of any SQLite sidecar next to it, while
// the link is shown, after it expired, and after an orderly close and a
// reopen; no row of any table, no log line, no other conversation. A
// reopened store shows the expired message again, never the link or the
// code. A failure names the boundary, the marker's kind and the file
// relative to the disposable root, never a marker, file bytes or a path.
func TestLoginSecretsLeaveNoDurableBytes(t *testing.T) {
	for _, lc := range loginLanguageCases {
		t.Run(lc.name, func(t *testing.T) {
			markers := map[string]string{"link": syntheticMarker(t, "LINK"), "code": syntheticMarker(t, "CODE")}
			secretLink := "https://login.example.com/device?state=" + markers["link"]
			root := t.TempDir()
			d := fake.New()
			lb := &logBuf{}
			f, closeFront := openDurableFront(t, root, d, lb, lc.instance, lc.person)
			a, b := f.twoThreads(t)
			f.lost(t, a, 1)
			f.stopped(t, b, 1)
			f.waitFirst(t, "the alert", func(m surface.Message) bool { return strings.Contains(m.Text, "#2 second") })

			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: secretLink, ShowCode: markers["code"], Expires: loginDeadline, NoCode: true})
			f.waitFirst(t, "the link and the code", func(m surface.Message) bool {
				return strings.Contains(m.Text, markers["link"]) && strings.Contains(m.Text, markers["code"])
			})
			observeNoDurableMarkers(t, "active link", root, f.fe.Outbox.Store, lb, markers)
			shown := len(f.driver.Calls(f.dm()))

			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Expired})
			expired := f.waitFirst(t, "the expiry", func(m surface.Message) bool { return !hasMarker(m.Text, markers) })
			if want := map[bool]string{false: "has expired", true: "期限が切れました"}[lc.ja]; !strings.Contains(expired.Text, want) {
				t.Error("the expiry is not in the owner's language")
			}
			observeNoDurableMarkers(t, "after expiry", root, f.fe.Outbox.Store, lb, markers)

			// Only the owner saw the markers, in posts and edits, before the
			// link expired.
			seen := map[string]bool{}
			for i, c := range f.driver.Calls(f.dm()) {
				for kind, m := range markers {
					if !strings.Contains(c.Message.Text, m) {
						continue
					}
					seen[kind] = true
					if c.Op != fake.OpPost && c.Op != fake.OpEdit {
						t.Errorf("the %s marker is in a %v call", kind, c.Op)
					}
					if i >= shown {
						t.Errorf("the %s marker was shown after the expiry", kind)
					}
				}
			}
			for kind := range markers {
				if !seen[kind] {
					t.Errorf("the %s marker was never shown to the owner", kind)
				}
			}
			for _, conv := range []surface.Conversation{chanConv, {Channel: "c9"}, f.conv(a), f.conv(b)} {
				for _, c := range f.driver.Calls(conv) {
					if hasMarker(c.Message.Text, markers) {
						t.Error("a marker is in another conversation")
					}
				}
			}

			// An orderly close, and the same store opened again by a new
			// front end on the same surface.
			closeFront()
			observeNoDurableMarkers(t, "after close", root, nil, lb, markers)
			before := len(f.driver.Calls(f.dm()))
			f, _ = openDurableFront(t, root, d, lb, lc.instance, lc.person)
			waitFor(t, "the message shown again", func() bool { return len(f.driver.Calls(f.dm())) > before })
			observeNoDurableMarkers(t, "after reopen", root, f.fe.Outbox.Store, lb, markers)
			again := f.driver.Calls(f.dm())
			for _, c := range again[before:] {
				if hasMarker(c.Message.Text, markers) {
					t.Errorf("the reopened store replayed a marker in a %v call", c.Op)
				}
			}
			if posts, m := f.dmPosts(); len(posts) != 1 || m.Text != expired.Text {
				t.Errorf("%d posts after the reopen, want the one message, edited to the expiry it showed", len(posts))
			}
		})
	}
}

// The detector is not vacuous: a marker committed to an ordinary table of a
// disposable store and deleted again is found in the bytes it left in the
// database's files, though no row holds it any more.
func TestLoginSecretDetectorFindsDeletedRows(t *testing.T) {
	root := t.TempDir()
	st := openDisposableStore(t, root)
	defer st.Close()
	markers := map[string]string{"probe": syntheticMarker(t, "PROBE")}
	ctx := context.Background()
	for _, q := range []string{`CREATE TABLE leak_probe (v TEXT)`, `INSERT INTO leak_probe (v) VALUES ('` + markers["probe"] + `')`, `DELETE FROM leak_probe`} {
		if _, err := st.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(redact(err, root))
		}
	}
	syncWrites(t, st, root)
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM leak_probe`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d probe rows left (%v)", n, redact(err, root))
	}
	if found := markerRows(t, st.DB, root, markers); len(found) != 0 {
		t.Fatalf("a deleted marker is in a live row: %v", found)
	}
	found, read := markerFiles(t, root, markers)
	if len(found) == 0 {
		t.Fatalf("the deleted marker was not found in the %d files read", len(read))
	}
	if !strings.Contains(strings.Join(found, " "), filepath.Base(store.File)) {
		t.Errorf("found the deleted marker in %v, want it in the database or a sidecar", found)
	}
}

// openDurableFront is newFront over a store under root that the test closes
// and opens again, with the surface d and the log lb kept across both, the
// owner's language set and the event reader and login loop running.
// closeFront stops them and the outbox, then closes the store.
func openDurableFront(t *testing.T, root string, d *fake.Driver, lb *logBuf, instance, person string) (f *front, closeFront func()) {
	t.Helper()
	st := openDisposableStore(t, root)
	lg := slog.New(slog.NewTextHandler(lb, nil))
	r := &starts{}
	fe := &FrontEnd{Name: "chat", Driver: d, Trigger: "!go", People: testPeople(), Log: lg,
		Outbox: &Outbox{Store: st, Client: "chat", Driver: d, People: testPeople(), Log: lg, Retry: 5 * time.Millisecond},
		Scopes: map[string]Scope{channel: {Enabled: true}, "off": {}}}
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Log: lg, Agent: "agent", Runner: r, Workspaces: workspaces{},
		People: testPeople(),
		Scopes: map[string]core.Scope{channel: {Enabled: true, Owner: "chat", ShowIn: []string{"chat:c9"}}, "off": {Owner: "chat"}},
		Owners: map[string]control.ScopeOwner{"chat": fe}}
	fe.API = c.As
	withRelay(&fakeRelay{})(fe)
	f = &front{fe: fe, driver: d, runner: r, log: lb, core: c}
	reportLanguage(f, instance, person)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { fe.Outbox.Run(ctx); close(done) }()
	stopLoops := f.running(t)
	var once sync.Once
	closeFront = func() {
		once.Do(func() {
			stopLoops()
			cancel()
			<-done
			if err := st.Close(); err != nil {
				t.Errorf("closing the store: %v", redact(err, root))
			}
		})
	}
	t.Cleanup(closeFront)
	return f, closeFront
}

// openDisposableStore is openStore with the root kept out of a failure.
func openDisposableStore(t *testing.T, root string) *store.Store {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(store.File)), 0o700); err != nil {
		t.Fatal(redact(err, root))
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(redact(err, root))
	}
	return st
}

// observeNoDurableMarkers fails the test when a marker is in a file under
// root, a row of any table of st (nil once it is closed) or the log. The
// store's writes are synchronized first; nothing is checkpointed, vacuumed
// or removed.
func observeNoDurableMarkers(t *testing.T, boundary, root string, st *store.Store, lb *logBuf, markers map[string]string) {
	t.Helper()
	if st != nil {
		syncWrites(t, st, root)
	}
	found, read := markerFiles(t, root, markers)
	for _, s := range found {
		t.Errorf("%s: a marker is stored: %s", boundary, s)
	}
	db := filepath.ToSlash(store.File)
	if !slices.Contains(read, db) {
		t.Errorf("%s: the database was not read (read %v)", boundary, read)
	}
	if st != nil {
		if !slices.Contains(read, db+"-wal") {
			t.Errorf("%s: the open store has no WAL to read (read %v)", boundary, read)
		}
		for _, s := range markerRows(t, st.DB, root, markers) {
			t.Errorf("%s: a marker is in a row: %s", boundary, s)
		}
	}
	for _, line := range lb.lines() {
		if hasMarker(line, markers) {
			t.Errorf("%s: a marker is in the log", boundary)
		}
	}
}

// syncWrites returns once every write the store took before it is
// committed: the store has one connection, and an immediate transaction
// takes it and the write lock. It writes nothing.
func syncWrites(t *testing.T, st *store.Store, root string) {
	t.Helper()
	tx, err := st.DB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(redact(err, root))
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(redact(err, root))
	}
}

// markerFiles reads every regular file under root, the database and every
// SQLite sidecar that exists, as bytes. It returns each file and marker kind
// found, and the files read, by their paths relative to root.
func markerFiles(t *testing.T, root string, markers map[string]string) (found, read []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		read = append(read, rel)
		for _, kind := range sortedKinds(markers) {
			if bytes.Contains(b, []byte(markers[kind])) {
				found = append(found, rel+": "+kind)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the stored files: %v", redact(err, root))
	}
	return found, read
}

// markerRows reads every column of every row of every table in db and
// returns each table and marker kind found.
func markerRows(t *testing.T, db *sql.DB, root string, markers map[string]string) []string {
	t.Helper()
	ctx := context.Background()
	var tables []string
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(redact(err, root))
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(redact(err, root))
		}
		tables = append(tables, name)
	}
	if err := errorsOf(rows); err != nil {
		t.Fatal(redact(err, root))
	}
	if len(tables) == 0 {
		t.Fatal("the store has no tables")
	}
	var found []string
	for _, table := range tables {
		rows, err := db.QueryContext(ctx, `SELECT * FROM "`+strings.ReplaceAll(table, `"`, `""`)+`"`)
		if err != nil {
			t.Fatalf("reading %s: %v", table, redact(err, root))
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(redact(err, root))
		}
		hit := map[string]bool{}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(redact(err, root))
			}
			for _, v := range vals {
				var s string
				switch v := v.(type) {
				case []byte:
					s = string(v)
				case string:
					s = v
				default:
					s = fmt.Sprint(v)
				}
				for kind, m := range markers {
					if strings.Contains(s, m) {
						hit[kind] = true
					}
				}
			}
		}
		if err := errorsOf(rows); err != nil {
			t.Fatal(redact(err, root))
		}
		for _, kind := range sortedKinds(markers) {
			if hit[kind] {
				found = append(found, table+": "+kind)
			}
		}
	}
	return found
}

// errorsOf closes rows and returns what iterating or closing them failed with.
func errorsOf(rows *sql.Rows) error {
	err := rows.Err()
	if cerr := rows.Close(); err == nil {
		err = cerr
	}
	return err
}

func sortedKinds(markers map[string]string) []string {
	kinds := make([]string, 0, len(markers))
	for k := range markers {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return kinds
}

func hasMarker(s string, markers map[string]string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// syntheticMarker is a marker no earlier run or other test wrote.
func syntheticMarker(t *testing.T, kind string) string {
	t.Helper()
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "HATAORISYNTHETIC" + kind + strings.ToUpper(hex.EncodeToString(b))
}

// redact is err without the disposable root, so a failure prints no path.
func redact(err error, root string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), root, "<root>"))
}
