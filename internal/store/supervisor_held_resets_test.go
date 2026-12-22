package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestSupervisorHeldResetHistoryMigrationPreservesBoundaries(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	at := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "supervisor_held_resets history" })
	if at < 0 {
		t.Fatal("history migration missing")
	}
	st, err := open(ctx, path, migrations[:at])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO supervisor_held_resets(scope,pos) VALUES('a',11),('b',22)`,
		`INSERT INTO supervisor_held(scope,thread,principal,text,at) VALUES('a',7,'person','pending work',123)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			st.Close()
			t.Fatal(err)
		}
	}
	st.Close()
	st, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, tc := range []struct {
		scope string
		pos   int
	}{{"a", 11}, {"b", 22}} {
		var pos int
		if err := st.DB.QueryRow(`SELECT pos FROM supervisor_held_resets WHERE scope=?`, tc.scope).Scan(&pos); err != nil || pos != tc.pos {
			t.Fatalf("%s boundary=%d err=%v", tc.scope, pos, err)
		}
	}
	if _, err := st.DB.Exec(`INSERT INTO supervisor_held_resets(scope,pos) VALUES('a',33)`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT count(*) FROM supervisor_held_resets`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("boundaries=%d err=%v", n, err)
	}
	var text string
	if err := st.DB.QueryRow(`SELECT text FROM supervisor_held`).Scan(&text); err != nil || text != "pending work" {
		t.Fatalf("held text=%q err=%v", text, err)
	}
}

// Boundaries kept before the thread was recorded stay, as the own thread's
// (0); after it, two threads may keep a boundary at one position (#3013).
func TestSupervisorHeldResetThreadMigrationKeepsBoundaries(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	at := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "supervisor_held_resets thread" })
	if at < 0 {
		t.Fatal("thread migration missing")
	}
	st, err := open(ctx, path, migrations[:at])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO supervisor_held_resets(scope,pos) VALUES('a',11),('a',22),('b',22)`); err != nil {
		st.Close()
		t.Fatal(err)
	}
	st.Close()
	st, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var n int
	if err := st.DB.QueryRow(`SELECT count(*) FROM supervisor_held_resets WHERE thread=0`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("own boundaries=%d err=%v", n, err)
	}
	if _, err := st.DB.Exec(`INSERT INTO supervisor_held_resets(scope,pos,thread) VALUES('a',22,5),('a',22,6)`); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT count(*) FROM supervisor_held_resets WHERE scope='a' AND pos=22`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("boundaries at 22=%d err=%v", n, err)
	}
}
