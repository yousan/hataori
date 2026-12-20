package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSupervisorFallbackUpgradePreservesHeldRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	var before []Migration
	for i, m := range migrations {
		if m.Name == supervisorFallbackMigration.Name {
			before = migrations[:i]
			break
		}
	}
	if before == nil {
		t.Fatal("fallback migration missing")
	}
	s, err := open(ctx, path, before)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO supervisor_stops(scope,thread,pos,until,known,active) VALUES('scope',7,42,1000,1,1);
		INSERT INTO supervisor_held(scope,thread,principal,text,at,wake) VALUES('scope',7,'person','only copy of held input',999,'accepted-wake')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var text, wake string
	var pos, active int
	if err := s.DB.QueryRow(`SELECT h.text,h.wake,s.pos,s.active FROM supervisor_held h JOIN supervisor_stops s ON s.scope=h.scope`).Scan(&text, &wake, &pos, &active); err != nil {
		t.Fatal(err)
	}
	if text != "only copy of held input" || wake != "accepted-wake" || pos != 42 || active != 1 {
		t.Fatalf("upgrade changed pending work: %q %q %d %d", text, wake, pos, active)
	}
	for _, table := range []string{"supervisor_fallbacks", "supervisor_fallback_notices"} {
		var count int
		if err := s.DB.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s: %d, %v", table, count, err)
		}
	}
}
