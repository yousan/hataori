package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestTrustGenerationUpgradePreservesExactRecords(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	i := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == trustGeneration.Name })
	if i < 0 {
		t.Fatal("missing migration")
	}
	s, err := open(ctx, filepath.Join(root, File), migrations[:i])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO trusted_files(id,scope,repo,file,trusted_by,created_at) VALUES(7,'garden','https://example.test/garden.git','.mcp.json','synthetic-owner',1000)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var scope, repo, file, by, generation string
	var at int64
	if err := s.DB.QueryRow(`SELECT scope,repo,file,trusted_by,created_at,generation FROM trusted_files WHERE id=7`).Scan(&scope, &repo, &file, &by, &at, &generation); err != nil || scope != "garden" || repo != "https://example.test/garden.git" || file != ".mcp.json" || by != "synthetic-owner" || at != 1000 || len(generation) != 32 {
		t.Fatal("upgrade changed visible record", err)
	}
}
