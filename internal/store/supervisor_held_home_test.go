package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

// A database that already has every step main ships must get the home column
// when it is opened with this build, and keep the message it holds (#2019).
func TestSupervisorHeldHomeUpgradePreservesHeldRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	at := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "supervisor_held.home" })
	if at < 0 {
		t.Fatal("home migration missing")
	}
	// What main ships: every step except this one. A database at that version
	// must take this step, and no other, when it is opened with the full list.
	main := slices.Concat(migrations[:at:at], migrations[at+1:])
	s, err := open(ctx, path, main)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO supervisor_held(scope,thread,principal,text,at,wake) VALUES('scope',7,'person','only copy of held input',999,'accepted-wake')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var text, wake string
	var home int
	if err := s.DB.QueryRow(`SELECT text,wake,home FROM supervisor_held`).Scan(&text, &wake, &home); err != nil {
		t.Fatal(err)
	}
	if text != "only copy of held input" || wake != "accepted-wake" || home != 0 {
		t.Fatalf("upgrade changed pending work: %q %q home=%d", text, wake, home)
	}
}
