package attachments

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestRecoveryCapacityIncludesConcurrentUnmovedReservations(t *testing.T) {
	m, _ := fixture(t)
	first, err := m.reserveRecovery(1, 60<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	// The first creation has not moved any files into recovery yet.
	var wg sync.WaitGroup
	wg.Add(4)
	for range 4 {
		go func() {
			defer wg.Done()
			release, err := m.reserveRecovery(1, 60<<20)
			if err == nil {
				release()
				t.Error("unmoved reservation was ignored")
			}
		}()
	}
	wg.Wait()
	first()
	first() // completion callbacks release once even if observed again
	next, err := m.reserveRecovery(1, 60<<20)
	if err != nil {
		t.Fatal("completed reservation was not released", err)
	}
	next()
}

func TestOrdinaryAttachmentsShareRecoveryCapacity(t *testing.T) {
	m, source := fixture(t)
	root, err := m.recoveryRoot(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("retained", 0700); err != nil {
		t.Fatal(err)
	}
	f, err := root.OpenFile("retained/work", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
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
	source.files["text"] = []byte("new attachment")
	out := resolve(t, m, "message", control.IncomingFile{Name: "brief.md", URL: "text"})
	if len(out) != 1 || out[0].Path != "" || out[0].Reason == "" {
		t.Fatalf("ordinary attachment ignored recovery capacity: %+v", out)
	}
	st, err := os.Stat(filepath.Join(m.Root, "state", recoveryDirectory, "1", "retained", "work"))
	if err != nil || st.Size() != SessionLimit {
		t.Fatal("retained work changed", err)
	}
	if _, _, _, err := m.Prepare(context.Background(), 1, "scope-file", []LocalFile{{Name: "brief.md", Data: []byte("new")}}); err == nil {
		t.Fatal("scope copies ignored recovery capacity")
	}
}

// A file start reserves its projected bytes against the originating session
// and must give them back once the creating transaction finishes, committed or
// not. Otherwise every handoff would shrink the origin's budget until restart.
func TestFileStartReleasesOriginReservation(t *testing.T) {
	for _, committed := range []bool{true, false} {
		name := "rolled back"
		if committed {
			name = "committed"
		}
		t.Run(name, func(t *testing.T) {
			m, _ := fixture(t)
			ctx := context.Background()
			refs, _, releasePrepared, err := m.Prepare(ctx, 1, "prepare", []LocalFile{{Name: "brief.md", Data: []byte("handoff brief")}})
			if err != nil {
				t.Fatal(err)
			}
			defer releasePrepared()
			projected := int64(len("handoff brief"))
			var done func(bool)
			err = m.Store.Update(ctx, func(tx *store.Tx) error {
				if _, err := tx.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',0,0)`); err != nil {
					return err
				}
				_, done, err = m.ResolveTx(ctx, tx, 2, "delivery", refs)
				if err != nil {
					return err
				}
				if got := reserved(m, 1); got != projected {
					t.Errorf("file start reserved %d bytes, want %d", got, projected)
				}
				if !committed {
					return errRolledBack
				}
				return nil
			})
			if committed && err != nil || !committed && !errors.Is(err, errRolledBack) {
				t.Fatal(err)
			}
			done(committed)
			// Leave the origin less than twice the projection, so the same
			// projection fits again only if the first one was released.
			pad(t, m, 1, room(t, m, 1)-projected-projected/2)
			if release, err := m.reserveRecovery(1, 2*projected); err == nil {
				release()
				t.Fatal("padding left room for two projections")
			}
			release, err := m.reserveRecovery(1, projected)
			if err != nil {
				t.Fatalf("file start kept its reservation (%d bytes still reserved): %v", reserved(m, 1), err)
			}
			release()
		})
	}
}

var errRolledBack = errors.New("rolled back")

func reserved(m *Manager, origin int64) int64 {
	m.recoveryMu.Lock()
	defer m.recoveryMu.Unlock()
	return m.recoveryReserved[origin]
}

// room is the origin's budget left after its own files and its recovery storage.
func room(t *testing.T, m *Manager, origin int64) int64 {
	t.Helper()
	dir, err := m.directory(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	n, err := used(dir)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := m.recoveryRoot(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	count := 0
	retained, err := recoveryBytes(recovery, 0, &count)
	if err != nil {
		t.Fatal(err)
	}
	return SessionLimit - n - retained
}

// pad adds a sparse file of size bytes to the origin's own directory.
func pad(t *testing.T, m *Manager, origin, size int64) {
	t.Helper()
	dir, err := m.directory(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	f, err := dir.OpenFile("padding", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// fullWithPrunableCopies leaves session 1 with three delivered 4 MiB copies,
// 58 MiB of retained recovery and a 30 MiB start still being made: 100 MiB.
func fullWithPrunableCopies(t *testing.T, m *Manager, s *source, delivered int) ([]control.InputFile, string) {
	t.Helper()
	s.files["old"] = bytes.Repeat([]byte("a"), 4<<20)
	var files []control.InputFile
	for _, k := range []string{"first", "second", "third"} {
		files = append(files, resolve(t, m, k, control.IncomingFile{Name: "old.txt", URL: "old"})[0])
	}
	if err := m.Store.Update(context.Background(), func(tx *store.Tx) error {
		return GivenTx(context.Background(), tx, 1, files[:delivered])
	}); err != nil {
		t.Fatal(err)
	}
	release, err := m.reserveRecovery(1, 30<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	root, err := m.recoveryRoot(1)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("retained", 0700); err != nil {
		t.Fatal(err)
	}
	f, err := root.OpenFile("retained/work", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(58 << 20); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return files, filepath.Join(m.Root, "state", recoveryDirectory, "1", "retained", "work")
}

func checkPruned(t *testing.T, files []control.InputFile, pruned int, recovery string) {
	t.Helper()
	for i, f := range files {
		_, err := os.Lstat(f.Path)
		if i < pruned && !os.IsNotExist(err) {
			t.Errorf("delivered copy %d was not pruned: %v", i, err)
		}
		if i >= pruned && err != nil {
			t.Errorf("copy %d was removed: %v", i, err)
		}
	}
	if st, err := os.Stat(recovery); err != nil || st.Size() != 58<<20 {
		t.Error("retained recovery changed", err)
	}
}

func TestOrdinaryAttachmentPrunesDeliveredCopiesForRecovery(t *testing.T) {
	m, s := fixture(t)
	files, recovery := fullWithPrunableCopies(t, m, s, 3)
	s.files["new"] = bytes.Repeat([]byte("b"), 1<<20)
	out := resolve(t, m, "new", control.IncomingFile{Name: "new.txt", URL: "new"})
	if len(out) != 1 || out[0].Path == "" || out[0].Reason != "" {
		t.Fatalf("delivered copies were not pruned to make room: %+v", out)
	}
	// 8 + 58 + 30 + 1 MiB fit: only the oldest delivered copy goes.
	checkPruned(t, files, 1, recovery)
}

func TestPreparePrunesDeliveredCopiesForRecovery(t *testing.T) {
	m, s := fixture(t)
	files, recovery := fullWithPrunableCopies(t, m, s, 3)
	_, metadata, release, err := m.Prepare(context.Background(), 1, "scope-file", []LocalFile{{Name: "brief.md", Data: bytes.Repeat([]byte("c"), 1<<20)}})
	if err == nil {
		defer release()
	}
	if err != nil || len(metadata) != 1 || metadata[0].Path == "" {
		t.Fatalf("scope snapshot was refused although delivered copies could go: %+v %v", metadata, err)
	}
	checkPruned(t, files, 1, recovery)
}

func TestFullBudgetKeepsRecoveryAndUndeliveredCopies(t *testing.T) {
	m, s := fixture(t)
	files, recovery := fullWithPrunableCopies(t, m, s, 1)
	// Even without the one delivered copy, 8 + 58 + 30 + 5 MiB do not fit.
	s.files["new"] = bytes.Repeat([]byte("b"), 5<<20)
	out := resolve(t, m, "new", control.IncomingFile{Name: "new.txt", URL: "new"})
	if len(out) != 1 || out[0].Path != "" || !strings.Contains(out[0].Reason, "session storage limit") {
		t.Fatalf("over the budget: %+v", out)
	}
	checkPruned(t, files, 1, recovery)
}
