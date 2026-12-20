package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestClosedByAgeUpgradePreservesManualClosure(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	at := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "threads.closed_by_age" })
	if at < 0 {
		t.Fatal("age closure migration missing")
	}
	s, err := open(ctx, path, migrations[:at])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at,workspace) VALUES(1,'s','manual','owner','closed',1,2,'kept')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var state, workspace string
	var marker bool
	if err := s.DB.QueryRow(`SELECT state,workspace,closed_by_age FROM threads WHERE id=1`).Scan(&state, &workspace, &marker); err != nil {
		t.Fatal(err)
	}
	if state != "closed" || workspace != "kept" || marker {
		t.Fatalf("state=%q workspace=%q age=%v", state, workspace, marker)
	}
}
