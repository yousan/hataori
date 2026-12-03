package dashboardplan

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRepositoryRefusesUnsafeStorageWithoutRepair(t *testing.T) {
	for _, kind := range []string{"corrupt", "unknown-field", "oversized", "public", "symlink", "hardlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.save()
			f.r.Close()
			name := filepath.Join(f.dir, journalName)
			original := f.bytes()
			sentinel := filepath.Join(t.TempDir(), "untouched")
			if err := os.WriteFile(sentinel, original, 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "corrupt":
				if err := os.WriteFile(name, []byte("not-json"), 0600); err != nil {
					t.Fatal(err)
				}
			case "unknown-field":
				if err := os.WriteFile(name, bytes.Replace(original, []byte(`"version":1`), []byte(`"version":1,"credential":"do-not-retain"`), 1), 0600); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.WriteFile(name, bytes.Repeat([]byte(" "), maxJournal+1), 0600); err != nil {
					t.Fatal(err)
				}
			case "public":
				if err := os.Chmod(name, 0644); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				var err error
				switch kind {
				case "symlink":
					err = os.Symlink(sentinel, name)
				case "hardlink":
					err = os.Link(sentinel, name)
				case "directory":
					err = os.Mkdir(name, 0700)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(name)
			if r, err := Open(f.dir, f.b.Instance); !errors.Is(err, ErrStorage) {
				if r != nil {
					r.Close()
				}
				t.Fatal("unsafe state admitted", err)
			}
			after, _ := os.ReadFile(name)
			if !bytes.Equal(before, after) {
				t.Fatal("existing state repaired or overwritten")
			}
			got, err := os.ReadFile(sentinel)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatal("outside sentinel changed", err)
			}
		})
	}
}

func TestRepositoryMissingJournalIsNotReinitializedWhileOpen(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	if err := os.Rename(filepath.Join(f.dir, journalName), filepath.Join(f.dir, "preserved.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), f.choice("https://other.example"), f.expires, f.now); !errors.Is(err, ErrStorage) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(f.dir, journalName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing journal silently replaced", err)
	}
}

func TestRepositoryClosedAndInvalidLifetime(t *testing.T) {
	f := newFixture(t)
	for _, expires := range []time.Time{time.Time{}, f.now, f.now.Add(-time.Second), f.now.Add(maxLifetime + time.Second)} {
		if _, err := f.r.Save(f.b, f.id, 0, []byte(source), f.plan, expires, f.now); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid expiry accepted", err)
		}
	}
	if _, err := f.r.Save(f.b, strings.Repeat("a", 33), 0, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	p := f.save()
	f.r.Close()
	if _, err := f.r.Load(f.b, f.id, p.Revision, []byte(source), f.now); !errors.Is(err, ErrStorage) {
		t.Fatal("closed repository loaded", err)
	}
	if _, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrStorage) {
		t.Fatal("closed repository saved", err)
	}
}

func TestRepositoryRejectsUnsafeDirectoryAndLock(t *testing.T) {
	f := newFixture(t)
	f.r.Close()
	if err := os.Chmod(f.dir, 0755); err != nil {
		t.Fatal(err)
	}
	if r, err := Open(f.dir, f.b.Instance); !errors.Is(err, ErrStorage) {
		if r != nil {
			r.Close()
		}
		t.Fatal(err)
	}
	if err := os.Chmod(f.dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "linked-root")
	if err := os.Symlink(f.dir, link); err != nil {
		t.Fatal(err)
	}
	if r, err := Open(link, f.b.Instance); !errors.Is(err, ErrStorage) {
		if r != nil {
			r.Close()
		}
		t.Fatal(err)
	}
	lock := filepath.Join(f.dir, "repository.lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(journalName, lock); err != nil {
		t.Fatal(err)
	}
	before := f.bytes()
	if r, err := Open(f.dir, f.b.Instance); !errors.Is(err, ErrStorage) {
		if r != nil {
			r.Close()
		}
		t.Fatal(err)
	}
	if !bytes.Equal(before, f.bytes()) {
		t.Fatal("lock link changed journal")
	}
}
