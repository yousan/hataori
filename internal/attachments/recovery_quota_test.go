package attachments

import (
	"context"
	"github.com/yousan/hataori/internal/control"
	"os"
	"path/filepath"
	"sync"
	"testing"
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
