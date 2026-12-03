package store

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestCallScanRestartAndIsolation(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	// Upgrade an existing database without touching any ordinary cursors.
	s, err := open(ctx, filepath.Join(root, File), migrations[:len(migrations)-1])
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO chat_cursors VALUES ('client', 73)`,
		`INSERT INTO chat_inbound VALUES ('client', 'channel', '', 'ordinary', 12)`,
		`INSERT INTO chat_inbound VALUES ('client', 'channel', 'thread', 'thread-cursor', 13)`,
	} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	cursor := "opaque\x00☃/z:a"
	for _, key := range [][2]string{{"client", "channel"}, {"other", "channel"}, {"client", "other"}} {
		p, err := s.CallScan(ctx, key[0], key[1])
		if err != nil || p != (CallScanCheckpoint{}) {
			t.Fatalf("absent = %+v, %v", p, err)
		}
		err = s.Update(ctx, func(tx *Tx) error { return tx.AdvanceCallScan(ctx, key[0], key[1], 0, cursor+key[0]+key[1]) })
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, key := range [][2]string{{"client", "channel"}, {"other", "channel"}, {"client", "other"}} {
		p, err := s.CallScan(ctx, key[0], key[1])
		if err != nil || p != (CallScanCheckpoint{cursor + key[0] + key[1], 1}) {
			t.Fatalf("reopened = %+v, %v", p, err)
		}
	}
	var pos int
	var ordinary, thread string
	if err := s.DB.QueryRow(`SELECT pos FROM chat_cursors WHERE client='client'`).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT cursor FROM chat_inbound WHERE thread=''`).Scan(&ordinary); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT cursor FROM chat_inbound WHERE thread='thread'`).Scan(&thread); err != nil {
		t.Fatal(err)
	}
	if pos != 73 || ordinary != "ordinary" || thread != "thread-cursor" {
		t.Fatal("ordinary cursors changed")
	}
}

func TestCallScanCASAndRollback(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, newRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	advance := func(rev int64, cursor string) error {
		return s.Update(ctx, func(tx *Tx) error { return tx.AdvanceCallScan(ctx, "c", "ch", rev, cursor) })
	}
	if err := advance(1, "missing"); !errors.Is(err, ErrCallScanStale) {
		t.Fatalf("missing update: %v", err)
	}
	if err := advance(0, "first"); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []int64{0, 2} {
		if err := advance(rev, "skip"); !errors.Is(err, ErrCallScanStale) {
			t.Fatalf("stale: %v", err)
		}
	}
	aborted := errors.New("processing failed")
	err = s.Update(ctx, func(tx *Tx) error {
		if err := tx.AdvanceCallScan(ctx, "c", "ch", 1, "lost"); err != nil {
			return err
		}
		p, err := tx.CallScan(ctx, "c", "ch")
		if err != nil || p != (CallScanCheckpoint{"lost", 2}) {
			t.Fatalf("transaction read: %+v %v", p, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_cursors VALUES ('rollback', 1)`); err != nil {
			return err
		}
		return aborted
	})
	if !errors.Is(err, aborted) {
		t.Fatal(err)
	}
	p, err := s.CallScan(ctx, "c", "ch")
	if err != nil || p != (CallScanCheckpoint{"first", 1}) {
		t.Fatalf("rollback: %+v %v", p, err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM chat_cursors WHERE client='rollback'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("side effect: %d %v", count, err)
	}
	// Two writers that observed revision 1 can commit exactly one advancement.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, value := range []string{"", "first"} {
		wg.Add(1)
		go func(v string) { defer wg.Done(); results <- advance(1, v) }(value)
	}
	wg.Wait()
	close(results)
	successes, stale := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrCallScanStale) {
			stale++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("writers: %d success, %d stale", successes, stale)
	}
	p, err = s.CallScan(ctx, "c", "ch")
	if err != nil || p.Revision != 2 {
		t.Fatalf("winner: %+v %v", p, err)
	}
	// Returning to an earlier cursor never makes an old revision valid again.
	if err := advance(2, "first"); err != nil {
		t.Fatal(err)
	}
	if err := advance(1, "ABA"); !errors.Is(err, ErrCallScanStale) {
		t.Fatalf("ABA: %v", err)
	}
}

func TestCallScanMetadataBounds(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, newRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, c := range []struct {
		client, channel, cursor string
		revision                int64
	}{
		{"", "ch", "", 0}, {"c", "", "", 0}, {strings.Repeat("c", 513), "ch", "", 0}, {"c", strings.Repeat("x", 513), "", 0},
		{"c", "ch", strings.Repeat("x", 4097), 0}, {"c", "ch", "", -1}, {"c", "ch", "", math.MaxInt64},
	} {
		err := s.Update(ctx, func(tx *Tx) error { return tx.AdvanceCallScan(ctx, c.client, c.channel, c.revision, c.cursor) })
		if !errors.Is(err, errCallScanInvalid) {
			t.Fatalf("invalid metadata accepted: %v", err)
		}
	}
	if _, err := s.CallScan(ctx, "", "ch"); !errors.Is(err, errCallScanInvalid) {
		t.Fatal(err)
	}
	cursor := strings.Repeat("☃", 1365) + "x" // 4096 bytes
	if err := s.Update(ctx, func(tx *Tx) error {
		return tx.AdvanceCallScan(ctx, strings.Repeat("c", 512), strings.Repeat("h", 512), 0, cursor)
	}); err != nil {
		t.Fatal(err)
	}
	// SQL constraints also count bytes beyond NUL, not characters.
	if _, err := s.DB.Exec(`INSERT INTO chat_call_scans VALUES ('c', 'h', ?, 1)`, "\x00"+strings.Repeat("x", 4096)); err == nil {
		t.Fatal("schema accepted oversized metadata")
	}
}
