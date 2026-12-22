package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestConversationLimitsMigrationPreservesNames(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	i := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == conversationLimits.Name })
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
	if _, err := s.DB.Exec(`INSERT INTO dashboard_conversation_limits(scope,binding,cap,revision) VALUES('garden','fixture',2,1)`); err != nil {
		t.Fatal(err)
	}
}
