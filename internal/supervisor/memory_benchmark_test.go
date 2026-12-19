package supervisor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// This bounds the synchronous comparison cost with a full supported tree.
// Hard links share fixture bytes: this measures cached reads/hashing, not
// cold-storage latency and not an input-latency service-level guarantee.
func BenchmarkMemoryTransactionMaxTree(b *testing.B) {
	ctx := context.Background()
	root, dir := b.TempDir(), b.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		b.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	s := &Sessions{Core: &core.Core{Store: st}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	notes := filepath.Join(dir, "notes")
	if err := os.Mkdir(notes, 0700); err != nil {
		b.Fatal(err)
	}
	sample := filepath.Join(b.TempDir(), "sample")
	if err := os.WriteFile(sample, make([]byte, FileMax), 0600); err != nil {
		b.Fatal(err)
	}
	for i := range listMax {
		if err := os.Link(sample, filepath.Join(notes, fmt.Sprintf("note-%04d.md", i))); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := st.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,workspace,created_at,updated_at) VALUES(1,'s','conversation','p','idle','conversation',?,0,0)`, dir); err != nil {
		b.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,spec,created_at,updated_at) VALUES(1,1,'fake','idle','{}',0,0)`); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(listMax * FileMax))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := st.Update(ctx, func(tx *store.Tx) error {
			_, err := s.TurnContext(ctx, tx, 1)
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
}
