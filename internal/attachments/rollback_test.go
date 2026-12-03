package attachments

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

func TestCopyRollbackRemovesOnlyUnchangedUnpublishedFiles(t *testing.T) {
	for _, mode := range []string{"unchanged", "edited", "replacement", "symlink", "hard link"} {
		t.Run(mode, func(t *testing.T) {
			m, _ := fixture(t)
			ctx := context.Background()
			refs, _, err := m.Prepare(ctx, 1, "prepare", []LocalFile{{Name: "first.md", Data: []byte("original")}, {Name: "second.md", Data: []byte("original")}})
			if err != nil {
				t.Fatal(err)
			}
			m.sessionLimit = 12 // first copy fits, second must refuse
			var done func(bool)
			var path, keep string
			err = m.Store.Update(ctx, func(tx *store.Tx) error {
				if _, err := tx.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',0,0)`); err != nil {
					return err
				}
				_, done, err = m.ResolveTx(ctx, tx, 2, "delivery", refs)
				if err == nil {
					return errors.New("expected the second copy to refuse")
				}
				if qerr := tx.QueryRow(`SELECT path FROM input_attachments WHERE session_id=2 AND ordinal=0`).Scan(&path); qerr != nil {
					t.Fatal(qerr)
				}
				switch mode {
				case "edited":
					if err := os.Chmod(path, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("edited work"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(path, 0400); err != nil {
						t.Fatal(err)
					}
				case "replacement":
					p := filepath.Join(m.Root, "replacement")
					if err := os.WriteFile(p, []byte("original"), 0400); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(p, path); err != nil {
						t.Fatal(err)
					}
				case "symlink":
					keep = filepath.Join(m.Root, "outside")
					if err := os.WriteFile(keep, []byte("outside work"), 0400); err != nil {
						t.Fatal(err)
					}
					link := filepath.Join(m.Root, "link")
					if err := os.Symlink(keep, link); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(link, path); err != nil {
						t.Fatal(err)
					}
				case "hard link":
					keep = filepath.Join(m.Root, "kept")
					if err := os.Link(path, keep); err != nil {
						t.Fatal(err)
					}
				}
				return err
			})
			if err == nil || path == "" || done == nil {
				t.Fatalf("partial failure was not reached: %s %v", path, err)
			}
			done(false)
			if mode == "unchanged" {
				entries, err := os.ReadDir(filepath.Dir(path))
				if err != nil || len(entries) != 0 {
					t.Fatalf("rollback copies remain: %v %v", entries, err)
				}
				if _, err := m.Store.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',0,0)`); err != nil {
					t.Fatal(err)
				}
				if _, err := m.Resolve(ctx, 2, "", "next-session", refs[:1]); err != nil {
					t.Fatalf("reused session inherited failed-copy quota: %v", err)
				}
			} else {
				b, err := os.ReadFile(path)
				if err != nil || len(b) == 0 {
					t.Fatalf("changed work was lost: %q %v", b, err)
				}
				if keep != "" {
					if _, err := os.Stat(keep); err != nil {
						t.Fatal("external link was lost", err)
					}
				}
			}
		})
	}
}
