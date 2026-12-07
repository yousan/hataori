package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestChannelNamesMigrationPreservesExistingNames(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	i := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == channelNamesMigration.Name })
	if i < 0 {
		t.Fatal("missing migration")
	}
	s, err := open(ctx, filepath.Join(root, File), migrations[:i])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO names(client,channel,thread,name,updated_at) VALUES('fixture','garden','','Original channel',1)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var name string
	if err := s.DB.QueryRow(`SELECT name FROM names WHERE client='fixture' AND channel='garden'`).Scan(&name); err != nil || name != "Original channel" {
		t.Fatal("migration changed existing names", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO dashboard_channel_names(scope,binding,name,revision) VALUES('garden','binding','Dashboard label',1)`); err != nil {
		t.Fatal(err)
	}
}
