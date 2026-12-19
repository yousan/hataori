package attachments

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

func TestCopyRollbackPreservesCopiesOutsideReusedSession(t *testing.T) {
	for _, mode := range []string{"unchanged", "edited", "replacement", "symlink", "hard link", "open writer"} {
		t.Run(mode, func(t *testing.T) {
			m, _ := fixture(t)
			ctx := context.Background()
			refs, _, _, err := m.Prepare(ctx, 1, "prepare", []LocalFile{{Name: "first.md", Data: []byte("original")}, {Name: "second.md", Data: []byte("original")}})
			if err != nil {
				t.Fatal(err)
			}
			m.sessionLimit = 12 // first copy fits, second must refuse
			var done func(bool)
			var path, keep string
			var writer *os.File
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
				case "open writer":
					if err := os.Chmod(path, 0600); err != nil {
						t.Fatal(err)
					}
					var openErr error
					writer, openErr = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
					if openErr != nil {
						t.Fatal(openErr)
					}
					if err := os.Chmod(path, 0400); err != nil {
						t.Fatal(err)
					}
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
			if writer != nil {
				if _, err := writer.WriteString(" saved after rollback"); err != nil {
					t.Fatal(err)
				}
				if err := writer.Sync(); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
			}
			want := "original"
			if mode == "edited" {
				want = "edited work"
			}
			if mode == "open writer" {
				want = "original saved after rollback"
			}
			if mode == "unchanged" || mode == "edited" || mode == "hard link" || mode == "open writer" {
				found := false
				recovery := filepath.Join(m.Root, "state", recoveryDirectory)
				if err := filepath.WalkDir(recovery, func(path string, d os.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if d.Type().IsRegular() {
						b, err := os.ReadFile(path)
						if err != nil {
							return err
						}
						found = found || string(b) == want
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if !found {
					t.Fatalf("copy/editor work was not retained: %q", want)
				}
			}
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
			} else if mode == "replacement" || mode == "symlink" {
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

func TestRecoveryQuotaRefusesNewCopiesWithoutDiscardingRetainedData(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	refs, _, _, err := m.Prepare(ctx, 1, "prepare", []LocalFile{{Name: "brief.md", Data: []byte("original")}})
	if err != nil {
		t.Fatal(err)
	}
	root, err := m.recoveryRoot(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("retained", 0700); err != nil {
		t.Fatal(err)
	}
	f, err := root.OpenFile("retained/work", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(SessionLimit); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	root.Close()
	var done func(bool)
	err = m.Store.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',0,0)`); err != nil {
			return err
		}
		_, done, err = m.ResolveTx(ctx, tx, 2, "delivery", refs)
		return err
	})
	if err == nil {
		t.Fatal("full recovery storage accepted another copy")
	}
	if done != nil {
		done(false)
	}
	st, err := os.Stat(filepath.Join(m.Root, "state", recoveryDirectory, "1", "retained", "work"))
	if err != nil || st.Size() != SessionLimit {
		t.Fatalf("retained data changed: %v", err)
	}
	if err := CheckNewSession(m.Root, 2); err != nil {
		t.Fatalf("recovery quota contaminated a new session: %v", err)
	}
}

func TestNewSessionRefusesUnregisteredAttachmentState(t *testing.T) {
	m, _ := fixture(t)
	dir := filepath.Join(m.Root, "state", "sessions", "2", "attachments")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "unknown")
	if err := os.WriteFile(path, []byte("work"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := CheckNewSession(m.Root, 2); err == nil {
		t.Fatal("a new session could inherit unknown attachments")
	}
	if next, err := FreshSessionID(context.Background(), m.Root, 2); err != nil || next != 3 {
		t.Fatalf("retained state blocked future allocation: %d %v", next, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "work" {
		t.Fatal("unknown work changed", err)
	}
}

func TestRollbackRelocationNeverOverwritesAnExistingEntry(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"source": "copy", "destination": "existing work"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0400); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := relocateCopy(int(f.Fd()), "source", int(f.Fd()), "destination"); err == nil {
		t.Fatal("relocation overwrote an existing entry")
	}
	for name, want := range map[string]string{"source": "copy", "destination": "existing work"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Fatalf("%s changed: %q %v", name, b, err)
		}
	}
}
