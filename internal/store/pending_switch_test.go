package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func openSwitchStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := open(context.Background(), path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func addSwitchThreads(t *testing.T, s *Store, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if _, err := s.DB.Exec(`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (?, 's', ?, 'owner', 'running', 0, 0)`, id, id); err != nil {
			t.Fatal(err)
		}
	}
}

func wantSwitch(t *testing.T, s *Store, thread int64, want PendingSwitch, wantOK bool) {
	t.Helper()
	got, ok, err := s.PendingSwitch(context.Background(), thread)
	if err != nil || ok != wantOK || got != want {
		t.Fatalf("thread %d: pending switch %+v %v %v, want %+v %v", thread, got, ok, err, want, wantOK)
	}
}

func TestPendingSwitchPutGetReplaceCancel(t *testing.T) {
	ctx := context.Background()
	s := openSwitchStore(t, filepath.Join(newRoot(t), File))
	defer s.Close()
	addSwitchThreads(t, s, 1, 2)

	wantSwitch(t, s, 1, PendingSwitch{}, false)
	first := PendingSwitch{Agent: "codex", Model: "m1", Effort: "high", AskedBy: "alice"}
	if err := s.PutPendingSwitch(ctx, 1, first); err != nil {
		t.Fatal(err)
	}
	wantSwitch(t, s, 1, first, true)
	wantSwitch(t, s, 2, PendingSwitch{}, false)

	second := PendingSwitch{Agent: "claude", AskedBy: "bob"}
	if err := s.PutPendingSwitch(ctx, 1, second); err != nil {
		t.Fatal(err)
	}
	wantSwitch(t, s, 1, second, true)
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM pending_agent_switches WHERE thread_id = 1`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d pending switches for the thread, %v", n, err)
	}

	if err := s.CancelPendingSwitch(ctx, 1); err != nil {
		t.Fatal(err)
	}
	wantSwitch(t, s, 1, PendingSwitch{}, false)
	if err := s.CancelPendingSwitch(ctx, 1); err != nil {
		t.Fatalf("cancel of none: %v", err)
	}
	if err := s.CancelPendingSwitch(ctx, 2); err != nil {
		t.Fatalf("cancel of none: %v", err)
	}

	for _, bad := range []PendingSwitch{{AskedBy: "alice"}, {Agent: "codex"}} {
		if err := s.PutPendingSwitch(ctx, 1, bad); !errors.Is(err, ErrPendingSwitchInvalid) {
			t.Fatalf("put %+v: %v", bad, err)
		}
	}
	wantSwitch(t, s, 1, PendingSwitch{}, false)
	if err := s.PutPendingSwitch(ctx, 99, first); err == nil {
		t.Fatal("put for a thread that does not exist succeeded")
	}
}

func TestPendingSwitchSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(newRoot(t), File)
	s := openSwitchStore(t, path)
	addSwitchThreads(t, s, 1)
	want := PendingSwitch{Agent: "codex", Model: "m", Effort: "low", AskedBy: "alice"}
	if err := s.PutPendingSwitch(ctx, 1, want); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openSwitchStore(t, path)
	defer s.Close()
	wantSwitch(t, s, 1, want, true)
}

func TestPendingSwitchTakenOnce(t *testing.T) {
	ctx := context.Background()
	s := openSwitchStore(t, filepath.Join(newRoot(t), File))
	defer s.Close()
	addSwitchThreads(t, s, 1, 2)
	want := PendingSwitch{Agent: "codex", AskedBy: "alice"}
	other := PendingSwitch{Agent: "claude", AskedBy: "bob"}
	if err := s.PutPendingSwitch(ctx, 1, want); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPendingSwitch(ctx, 2, other); err != nil {
		t.Fatal(err)
	}

	type result struct {
		p   PendingSwitch
		ok  bool
		err error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			p, ok, err := s.TakePendingSwitch(ctx, 1)
			results <- result{p, ok, err}
		}()
	}
	var got []PendingSwitch
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.ok {
			got = append(got, r.p)
		} else if r.p != (PendingSwitch{}) {
			t.Fatalf("a take that found none returned %+v", r.p)
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("two takes returned %+v, want it once", got)
	}
	wantSwitch(t, s, 1, PendingSwitch{}, false)
	if p, ok, err := s.TakePendingSwitch(ctx, 1); err != nil || ok {
		t.Fatalf("take after take: %+v %v %v", p, ok, err)
	}
	wantSwitch(t, s, 2, other, true)

	// A take whose transaction fails leaves the switch in place.
	boom := errors.New("boom")
	err := s.Update(ctx, func(tx *Tx) error {
		if p, ok, err := tx.TakePendingSwitch(ctx, 2); err != nil || !ok || p != other {
			t.Fatalf("take in tx: %+v %v %v", p, ok, err)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	wantSwitch(t, s, 2, other, true)
}

// The step adds its table, empty, and changes no table or row from the
// schema before it.
func TestPendingSwitchMigrationFromPreviousSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(newRoot(t), File)
	step := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == pendingSwitchMigration.Name })
	if step < 0 {
		t.Fatal("missing migration")
	}
	s, err := open(ctx, path, migrations[:step])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 's', 'a', 'owner', 'running', 1, 2)`,
		`INSERT INTO sessions (id, thread_id, agent, state, model, effort, created_at, updated_at) VALUES (1, 1, 'fake', 'running', 'm', 'high', 3, 4)`,
		`INSERT INTO turns (id, session_id, started_by, started_at) VALUES (1, 1, 'owner', 5)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	all := func() (schema []string, rows map[string][]string) {
		t.Helper()
		schema = dump(t, s.DB, `SELECT type, name, sql FROM sqlite_master WHERE name != 'pending_agent_switches' ORDER BY type, name`)
		rows = map[string][]string{}
		for _, table := range dump(t, s.DB, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT IN ('schema_version', 'pending_agent_switches')`) {
			table = table[:len(table)-1]
			rows[table] = dump(t, s.DB, `SELECT * FROM "`+table+`" ORDER BY rowid`)
		}
		return schema, rows
	}
	schemaBefore, rowsBefore := all()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = open(ctx, path, migrations[:step+1])
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, _ := s.Version(ctx); v != step+1 {
		t.Fatalf("version %d, want %d", v, step+1)
	}
	schemaAfter, rowsAfter := all()
	sameRows(t, "the schema", schemaAfter, schemaBefore)
	if len(rowsAfter) != len(rowsBefore) {
		t.Fatalf("%d tables, %d before", len(rowsAfter), len(rowsBefore))
	}
	for table, r := range rowsAfter {
		sameRows(t, table, r, rowsBefore[table])
	}
	wantSwitch(t, s, 1, PendingSwitch{}, false)
	if err := s.PutPendingSwitch(ctx, 1, PendingSwitch{Agent: "codex", AskedBy: "owner"}); err != nil {
		t.Fatal(err)
	}
}
