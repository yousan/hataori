package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
)

func TestRetireWaitsForOldIdentityStop(t *testing.T) {
	f := newFixture(t, options{})
	if _, err := f.st.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','own','owner','creating',0,0);
		INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'fake','closed',0,0),(2,1,'fake','creating',1,1)`); err != nil {
		t.Fatal(err)
	}
	dir := StateDir(f.root, 1)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(host.Status{Exited: true})
	if err := os.WriteFile(filepath.Join(dir, host.StatusFile), raw, 0600); err != nil {
		t.Fatal(err)
	}
	pending := make(chan struct{})
	f.run.ending = map[int64]chan struct{}{1: pending}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := f.run.Retire(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("outstanding old stop admitted replacement: %v", err)
	}
	close(pending)
	if err := f.run.Retire(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
}
