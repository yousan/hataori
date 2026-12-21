package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkerEffortMigrationPreservesNames(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	i := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == workerEffortMigration.Name })
	marks := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "conversation_marks" })
	quiet := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "supervisor_quiet_budget_holds" })
	scopes := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "stored_scopes" })
	if marks < 0 || quiet <= marks || scopes <= quiet || i <= scopes {
		t.Fatal("effort steps must follow the landed marks/quiet/stored-scopes prefix")
	}
	if i < 0 {
		t.Fatal("missing migration")
	}
	s, err := open(ctx, filepath.Join(root, File), migrations[:i])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO names(client,channel,thread,name,updated_at) VALUES('fixture','garden','','Original name',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO supervisor_quiet_budget_holds(scope,policy,until) VALUES('fixture','original-policy',12345)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var name string
	if err := s.DB.QueryRow(`SELECT name FROM names WHERE client='fixture'`).Scan(&name); err != nil || name != "Original name" {
		t.Fatal("existing names changed", err)
	}
	var policy string
	var until int64
	if err := s.DB.QueryRow(`SELECT policy,until FROM supervisor_quiet_budget_holds WHERE scope='fixture'`).Scan(&policy, &until); err != nil || policy != "original-policy" || until != 12345 {
		t.Fatal("landed quiet hold changed", policy, until, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO dashboard_worker_effort(scope,binding,effort,revision) VALUES('garden','fixture','high',1)`); err != nil {
		t.Fatal(err)
	}
}
