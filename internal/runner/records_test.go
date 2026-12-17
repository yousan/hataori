package runner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/host"
)

// boundTo returns the generations the stored sources and read proofs of
// session 1 are bound to, with how many rows hold each.
func boundTo(t *testing.T, x *reader) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range sourceTables {
		rows, err := x.r.Store.DB.Query(`SELECT handle, generation FROM ` + table + ` WHERE session_id = 1`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var h, g string
			if err := rows.Scan(&h, &g); err != nil {
				t.Fatal(err)
			}
			out[h]++
			out[g]++
		}
		rows.Close()
	}
	return out
}

// A removed thread's records are compressed and, as the thread is reopened,
// put back under a new file identity. The reads stored against the events
// file follow it: the session made again from the store, as a wake makes
// it, reads on instead of finding its events file replaced.
func TestReadsStayBoundAcrossCompressedRecords(t *testing.T) {
	ctx := context.Background()
	x := storedReader(t, fakeTerminalCodec(t))
	x.r.Root = t.TempDir()
	dir := StateDir(x.r.Root, 1)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(x.lv.dir, dir); err != nil {
		t.Fatal(err)
	}
	x.lv.dir = dir
	x.hooks(hookLine("h1", `{"t":"ready","session":"s"}`))
	x.commitStep()
	events := filepath.Join(dir, host.EventsFile)
	before, ok, err := eventsGeneration(ctx, dir)
	if err != nil || !ok {
		t.Fatalf("events file: %v %v", ok, err)
	}
	if n := boundTo(t, x)[before]; n == 0 {
		t.Fatalf("no stored read is bound to the events file: %v", boundTo(t, x))
	}

	if err := x.r.CompressRecords(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(events); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("events file after compression: %v", err)
	}
	if err := x.r.CompressRecords(ctx, 1); err != nil {
		t.Fatalf("compressing again: %v", err)
	}
	if err := x.r.ExpandRecords(ctx, 1); err != nil {
		t.Fatal(err)
	}
	after, ok, err := eventsGeneration(ctx, dir)
	if err != nil || !ok {
		t.Fatalf("events file put back: %v %v", ok, err)
	}
	if after == before {
		t.Skip("the file put back has the old identity; nothing to rebind")
	}
	bound := boundTo(t, x)
	for g := range bound {
		if g != after {
			t.Errorf("a stored read is bound to %q, not the events file put back (%q)", g, after)
		}
	}

	x.lv = x.rebuild(fakeTerminalCodec(t))
	x.hooks(hookLine("h2", `{"t":"turn","by":"caller"}`))
	x.commitStep()
}
