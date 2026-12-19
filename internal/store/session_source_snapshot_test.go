package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// These fixtures are normalized database facts, not agent/service output.
func sourceSnapshotFixture(t *testing.T) (*Store, string) {
	t.Helper()
	s, root := rebindFixture(t)
	for _, q := range []string{
		`UPDATE sessions SET log_start=id*10, screen_offset=id*20`,
		`INSERT INTO session_files(session_id,path,offset) VALUES(1,'notes.jsonl',40),(2,'sentinel',37)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return s, root
}

// Compare every column, including all session offsets and event metadata.
func sourceSnapshotState(t *testing.T, s *Store) []string {
	t.Helper()
	var state []string
	for _, q := range []string{
		`SELECT 'source', * FROM session_io_sources ORDER BY session_id,path`,
		`SELECT 'read', * FROM session_reads ORDER BY session_id,n`,
		`SELECT 'proof', * FROM session_read_proofs ORDER BY session_id,n`,
		`SELECT 'session', * FROM sessions ORDER BY id`,
		`SELECT 'file', * FROM session_files ORDER BY session_id,path`,
		`SELECT 'event', * FROM events ORDER BY pos`,
	} {
		rows, err := s.DB.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(cols))
			pointers := make([]any, len(cols))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			parts := make([]string, len(values))
			for i, value := range values {
				parts[i] = fmt.Sprint(value)
			}
			state = append(state, strings.Join(parts, "|"))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestReadSessionSourceCompleteOwnedFacts(t *testing.T) {
	s, _ := sourceSnapshotFixture(t)
	before := sourceSnapshotState(t, s)
	want := &SessionSourceSnapshot{Session: 1, Source: rebindOld, Reads: rebindReads()}
	got, err := s.ReadSessionSource(context.Background(), 1, "")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot = %+v, %v; want %+v", got, err, want)
	}
	// Mutate every reference-bearing part, including a historical proof.
	got.Reads[0].Proof.Digest = "caller changed"
	got.Reads[3].Proof.Source = rebindNew
	got.Reads[2].End = 999
	got.Reads = append(got.Reads, RetainedRead{N: 99})
	again, err := s.ReadSessionSource(context.Background(), 1, "")
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("caller changed later snapshot: %+v, %v", again, err)
	}
	if rows := sourceSnapshotState(t, s); !slices.Equal(rows, before) {
		t.Fatal("reading changed stored rows, including unrelated sentinels")
	}
	other, err := s.ReadSessionSource(context.Background(), 1, "notes.jsonl")
	wantOther := &SessionSourceSnapshot{Session: 1, Path: "notes.jsonl",
		Source: SourceIdentity{Handle: "f-2049-1002", Generation: "f-2049-1002"},
		Reads: []RetainedRead{{N: 2, Start: 0, End: 40, Proof: &RetainedProof{Digest: "d2",
			Source: SourceIdentity{Handle: "f-2049-1002", Generation: "f-2049-1002"}}}}}
	if err != nil || !reflect.DeepEqual(other, wantOther) {
		t.Fatalf("other path = %+v, %v; want %+v", other, err, wantOther)
	}
}

func TestReadSessionSourceEmptyReads(t *testing.T) {
	s, _ := sourceSnapshotFixture(t)
	if _, err := s.DB.Exec(`DELETE FROM session_reads WHERE session_id=1 AND path=''`); err != nil {
		t.Fatal(err)
	}
	before := sourceSnapshotState(t, s)
	got, err := s.ReadSessionSource(context.Background(), 1, "")
	if err != nil || got == nil || got.Source != rebindOld || len(got.Reads) != 0 {
		t.Fatalf("empty reads = %+v, %v", got, err)
	}
	if !slices.Equal(sourceSnapshotState(t, s), before) {
		t.Fatal("reading empty evidence changed rows")
	}
}

func TestReadSessionSourceRefusesWithoutFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session int64
		path    string
		setup   string
	}{
		{name: "zero session"},
		{name: "negative session", session: -1},
		{name: "missing session", session: 99},
		{name: "remote session", session: 3},
		{name: "missing source", session: 1, path: "missing"},
		{name: "attribution is not a source", session: 1, path: "@attr:e30"},
		{name: "nul path", session: 1, path: "\x00"},
		// Adversarial normalized mutation: fail after a valid first row.
		{name: "scan failure", session: 1, setup: `UPDATE session_reads SET end='invalid' WHERE session_id=1 AND n=3`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := sourceSnapshotFixture(t)
			if tc.setup != "" {
				if _, err := s.DB.Exec(tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			before := sourceSnapshotState(t, s)
			got, err := s.ReadSessionSource(context.Background(), tc.session, tc.path)
			if err == nil || got != nil {
				t.Fatalf("refusal = %+v, %v; want nil snapshot and error", got, err)
			}
			if !slices.Equal(sourceSnapshotState(t, s), before) {
				t.Fatal("refused read changed rows")
			}
		})
	}
}

// snapshotConnector wraps the real SQLite driver only to schedule a second
// connection after the identity SELECT has finished, or inject a read failure.
// No production callback or timing-dependent race is needed.
type snapshotConnector struct {
	drv   driver.Driver
	dsn   string
	hooks *snapshotHooks
}

type snapshotHooks struct {
	afterSource func()
	queryError  error
	readError   error
	closeError  error
	commitError error
	once        sync.Once
}

func (c snapshotConnector) Driver() driver.Driver { return c.drv }
func (c snapshotConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &snapshotConn{Conn: conn, hooks: c.hooks}, nil
}

type snapshotConn struct {
	driver.Conn
	hooks *snapshotHooks
}

func (c *snapshotConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return snapshotTx{Tx: tx, err: c.hooks.commitError}, nil
}

type snapshotTx struct {
	driver.Tx
	err error
}

func (tx snapshotTx) Commit() error {
	if tx.err != nil {
		return errors.Join(tx.err, tx.Rollback())
	}
	return tx.Tx.Commit()
}

func (c *snapshotConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(q, "LEFT JOIN session_read_proofs") && c.hooks.queryError != nil {
		return nil, c.hooks.queryError
	}
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if err != nil {
		return nil, err
	}
	r := &snapshotRows{Rows: rows}
	if strings.Contains(q, "JOIN session_io_sources src") {
		r.afterClose = func() {
			c.hooks.once.Do(func() {
				if c.hooks.afterSource != nil {
					c.hooks.afterSource()
				}
			})
		}
	}
	if strings.Contains(q, "LEFT JOIN session_read_proofs") {
		r.readError, r.closeError = c.hooks.readError, c.hooks.closeError
	}
	return r, nil
}

type snapshotRows struct {
	driver.Rows
	afterClose func()
	readError  error
	closeError error
	read       bool
}

func (r *snapshotRows) Next(dst []driver.Value) error {
	if r.read && r.readError != nil {
		return r.readError
	}
	r.read = true
	return r.Rows.Next(dst)
}

func (r *snapshotRows) Close() error {
	err := r.Rows.Close()
	if r.afterClose != nil {
		r.afterClose()
	}
	return errors.Join(err, r.closeError)
}

func snapshotReader(t *testing.T, s *Store, hooks *snapshotHooks) *Store {
	t.Helper()
	db := sql.OpenDB(snapshotConnector{drv: s.conn.drv, dsn: s.conn.dsn, hooks: hooks})
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return &Store{DB: db}
}

func TestReadSessionSourceConsistentAcrossConnections(t *testing.T) {
	s, _ := sourceSnapshotFixture(t)
	before := sourceSnapshotState(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var writeErr error
	reader := snapshotReader(t, s, &snapshotHooks{afterSource: func() {
		// Commit on the other real connection before collecting reads/proofs.
		writeErr = s.Update(ctx, func(tx *Tx) error {
			if err := tx.RebindSessionSource(ctx, rebindRequest()); err != nil {
				return err
			}
			for _, q := range []string{
				`DELETE FROM session_reads WHERE session_id=1 AND n=4`,
				`UPDATE session_reads SET end=249 WHERE session_id=1 AND n=3`,
				`UPDATE session_read_proofs SET digest='new digest' WHERE session_id=1 AND n=3`,
				`INSERT INTO session_reads(session_id,n,path,start,end) VALUES(1,7,'',249,301)`,
			} {
				if _, err := tx.ExecContext(ctx, q); err != nil {
					return err
				}
			}
			return nil
		})
	}})
	got, err := reader.ReadSessionSource(ctx, 1, "")
	if writeErr != nil {
		t.Fatalf("concurrent writer could not commit during read: %v", writeErr)
	}
	want := &SessionSourceSnapshot{Session: 1, Source: rebindOld, Reads: rebindReads()}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("mixed snapshot: %+v, %v; want before-write facts %+v", got, err, want)
	}
	afterWrite := sourceSnapshotState(t, s)
	want.Source = rebindNew
	want.Reads[0].Proof.Source = rebindNew
	want.Reads[1].Proof.Source = rebindNew
	want.Reads[1].Proof.Digest = "new digest"
	want.Reads[1].End = 249
	want.Reads = slices.Delete(want.Reads, 2, 3)
	want.Reads = append(want.Reads, RetainedRead{N: 7, Start: 249, End: 301})
	got, err = reader.ReadSessionSource(ctx, 1, "")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("new snapshot: %+v, %v; want after-write facts %+v", got, err, want)
	}
	if !slices.Equal(sourceSnapshotState(t, s), afterWrite) {
		t.Fatal("reader changed rows after concurrent write")
	}
	unrelated := func(rows []string) []string {
		return slices.DeleteFunc(slices.Clone(rows), func(row string) bool {
			if strings.HasPrefix(row, "source|1||") {
				return true
			}
			for _, n := range []int{1, 3, 4, 6, 7} {
				if strings.HasPrefix(row, fmt.Sprintf("read|1|%d|", n)) || strings.HasPrefix(row, fmt.Sprintf("proof|1|%d|", n)) {
					return true
				}
			}
			return false
		})
	}
	if !slices.Equal(unrelated(before), unrelated(afterWrite)) {
		t.Fatal("unrelated paths, sessions, offsets or events changed")
	}
}

func TestReadSessionSourceFailedAndCancelledReads(t *testing.T) {
	failed := errors.New("injected snapshot failure")
	for _, mode := range []string{"cancel before", "cancel after source", "query", "iteration", "close", "commit"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := sourceSnapshotFixture(t)
			before := sourceSnapshotState(t, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hooks := &snapshotHooks{}
			wantErr := failed
			switch mode {
			case "cancel before":
				cancel()
				wantErr = context.Canceled
			case "cancel after source":
				hooks.afterSource = cancel
				wantErr = context.Canceled
			case "iteration":
				hooks.readError = failed
			case "query":
				hooks.queryError = failed
			case "close":
				hooks.closeError = failed
			case "commit":
				hooks.commitError = failed
			}
			reader := snapshotReader(t, s, hooks)
			got, err := reader.ReadSessionSource(ctx, 1, "")
			if got != nil || !errors.Is(err, wantErr) {
				t.Fatalf("failed read = %+v, %v; want nil and %v", got, err, wantErr)
			}
			if !slices.Equal(sourceSnapshotState(t, s), before) {
				t.Fatal("failed read changed stored rows")
			}
			// Also prove the connection/transaction was released on failure.
			pingCtx, stopPing := context.WithTimeout(context.Background(), 5*time.Second)
			defer stopPing()
			if err := reader.DB.PingContext(pingCtx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
