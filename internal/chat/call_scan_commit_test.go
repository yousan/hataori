package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// These tests pass normalized facts, not service bytes. The trusted callback's
// inbox writes stand in for already-authorized processing of the references.
func completedCommitScan() callScanResult {
	conv := surface.Conversation{Channel: "served", Thread: "thread"}
	return callScanResult{
		Status: callTraversalStatus{Exhausted: true, Reason: "exhausted"},
		References: callTraversalDelta{
			Candidates: []surface.Conversation{conv},
			Messages:   []surface.MessageRef{{Conv: conv, ID: "message"}},
		},
	}
}

func newScanCommitStore(t *testing.T) (*store.Store, func() *store.Store) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	var s *store.Store
	open := func() {
		var err error
		s, err = store.Open(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
	}
	open()
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, func() *store.Store {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		open()
		return s
	}
}

func scanCommitCheckpoint(t *testing.T, s *store.Store, client, channel string, want store.CallScanCheckpoint) {
	t.Helper()
	got, err := s.CallScan(context.Background(), client, channel)
	if err != nil || got != want {
		t.Fatalf("checkpoint %s/%s = %+v, %v; want %+v", client, channel, got, err, want)
	}
}

func scanCommitWork(t *testing.T, s *store.Store, want int) {
	t.Helper()
	var got int
	err := s.DB.QueryRow(`SELECT count(*) FROM inbox`).Scan(&got)
	if err != nil || got != want {
		t.Fatalf("committed work = %d, %v; want %d", got, err, want)
	}
}

func scanCommitWrite(ctx context.Context, tx *store.Tx, _ callTraversalDelta) error {
	_, err := tx.Accept(ctx, "scan-work", []byte("authorized result"))
	return err
}

func seedScanCommit(t *testing.T, s *store.Store) {
	t.Helper()
	err := s.Update(context.Background(), func(tx *store.Tx) error {
		return tx.AdvanceCallScan(context.Background(), "client", "served", 0, "old")
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCallScanCommitRejectsIncomplete(t *testing.T) {
	// All seven non-complete combinations independently exercise the guard.
	for bits := 0; bits < 8; bits++ {
		if bits == 1 {
			continue
		}
		t.Run(fmt.Sprint(bits), func(t *testing.T) {
			s, reopen := newScanCommitStore(t)
			seedScanCommit(t, s)
			scan := completedCommitScan()
			scan.Status = callTraversalStatus{Exhausted: bits&1 != 0, Unsearched: bits&2 != 0, Discard: bits&4 != 0}
			called := false
			err := commitCallScan(context.Background(), s, callScanCommitOptions{"client", "served", 1, "next"}, scan,
				func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
					called = true
					return scanCommitWrite(ctx, tx, refs)
				})
			if err == nil || called {
				t.Fatalf("incomplete scan: err=%v callback=%v", err, called)
			}
			s = reopen()
			scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: "old", Revision: 1})
			scanCommitWork(t, s, 0)
		})
	}
}

func TestCallScanCommitRejectsForeignOrCancelled(t *testing.T) {
	for _, kind := range []string{"candidate", "message", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			s, reopen := newScanCommitStore(t)
			seedScanCommit(t, s)
			scan := completedCommitScan()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "candidate":
				scan.References.Candidates = append(scan.References.Candidates, surface.Conversation{Channel: "foreign", Thread: "other"})
			case "message":
				scan.References.Messages = append(scan.References.Messages, surface.MessageRef{Conv: surface.Conversation{Channel: "foreign", Thread: "other"}, ID: "other"})
			case "cancelled":
				cancel()
			}
			called := false
			err := commitCallScan(ctx, s, callScanCommitOptions{"client", "served", 1, "next"}, scan,
				func(context.Context, *store.Tx, callTraversalDelta) error { called = true; return nil })
			if err == nil || called {
				t.Fatalf("invalid scan: err=%v callback=%v", err, called)
			}
			if kind == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			s = reopen()
			scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: "old", Revision: 1})
			scanCommitWork(t, s, 0)
		})
	}
}

func TestCallScanCommitCheckpointFailureRollsBackWork(t *testing.T) {
	for _, kind := range []string{"stale", "oversized-cursor", "checkpoint-error", "callback-error", "cancelled-callback"} {
		t.Run(kind, func(t *testing.T) {
			s, reopen := newScanCommitStore(t)
			seedScanCommit(t, s)
			options := callScanCommitOptions{"client", "served", 1, "opaque-next"}
			callbackErr := errors.New("private callback body and error")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "stale":
				options.Revision = 0 // another writer has already committed revision 1
			case "oversized-cursor":
				options.NextCursor = strings.Repeat("x", 4097)
			case "checkpoint-error":
				_, err := s.DB.Exec(`CREATE TRIGGER refuse_scan BEFORE UPDATE ON chat_call_scans BEGIN SELECT RAISE(ABORT, 'checkpoint refused'); END`)
				if err != nil {
					t.Fatal(err)
				}
			}
			called := false
			err := commitCallScan(ctx, s, options, completedCommitScan(), func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
				called = true
				if err := scanCommitWrite(ctx, tx, refs); err != nil {
					return err
				}
				switch kind {
				case "callback-error":
					return callbackErr
				case "cancelled-callback":
					cancel()
				}
				return nil
			})
			if err == nil || !called {
				t.Fatalf("failed transaction: err=%v callback=%v", err, called)
			}
			if kind == "stale" && !errors.Is(err, store.ErrCallScanStale) {
				t.Fatal(err)
			}
			if kind == "callback-error" && !errors.Is(err, callbackErr) {
				t.Fatal(err)
			}
			s = reopen()
			scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: "old", Revision: 1})
			scanCommitWork(t, s, 0)
		})
	}
}

func TestCallScanCommitSuccessAndIsolation(t *testing.T) {
	ctx := context.Background()
	s, reopen := newScanCommitStore(t)
	for _, key := range [][2]string{{"other", "served"}, {"client", "other"}} {
		if err := s.Update(ctx, func(tx *store.Tx) error { return tx.AdvanceCallScan(ctx, key[0], key[1], 0, "neighbour") }); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{
		`INSERT INTO chat_cursors VALUES ('client', 73)`,
		`INSERT INTO chat_inbound VALUES ('client', 'served', '', 'ordinary', 12)`,
		`INSERT INTO chat_inbound VALUES ('client', 'served', 'thread', 'thread-cursor', 13)`,
	} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	scan := completedCommitScan()
	// Status text is neither a cursor nor checkpoint metadata.
	scan.Status.Reason = "private body or error"
	cursor := "opaque\x00☃/z:a"
	calls := 0
	apply := func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
		calls++
		if !reflect.DeepEqual(refs, scan.References) {
			t.Fatalf("references = %+v; want %+v", refs, scan.References)
		}
		return scanCommitWrite(ctx, tx, refs)
	}
	options := callScanCommitOptions{"client", "served", 0, cursor}
	if err := commitCallScan(ctx, s, options, scan, apply); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("callback calls = %d", calls)
	}
	s = reopen()
	scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: cursor, Revision: 1})
	scanCommitWork(t, s, 1)
	if err := commitCallScan(ctx, s, options, scan, apply); !errors.Is(err, store.ErrCallScanStale) {
		t.Fatalf("replayed revision: %v", err)
	}
	// Completed empty scans and unchanged/empty opaque cursors still advance.
	for i, next := range []string{cursor, ""} {
		options.Revision, options.NextCursor = int64(i+1), next
		err := commitCallScan(ctx, s, options, callScanResult{Status: callTraversalStatus{Exhausted: true}},
			func(_ context.Context, _ *store.Tx, refs callTraversalDelta) error {
				if len(refs.Candidates)+len(refs.Messages) != 0 {
					t.Fatal("nonempty references")
				}
				return nil
			})
		if err != nil {
			t.Fatal(err)
		}
		s = reopen()
		scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: next, Revision: int64(i + 2)})
	}
	scanCommitWork(t, s, 1)
	for _, key := range [][2]string{{"other", "served"}, {"client", "other"}} {
		scanCommitCheckpoint(t, s, key[0], key[1], store.CallScanCheckpoint{Cursor: "neighbour", Revision: 1})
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

func TestCallScanCommitCompetingRevision(t *testing.T) {
	for _, revision := range []int64{0, 1} {
		t.Run(fmt.Sprint(revision), func(t *testing.T) {
			ctx := context.Background()
			s, reopen := newScanCommitStore(t)
			if revision == 1 {
				seedScanCommit(t, s)
			}
			type outcome struct {
				cursor string
				err    error
			}
			start := make(chan struct{})
			results := make(chan outcome, 2)
			for _, cursor := range []string{"first", "second"} {
				go func() {
					<-start
					err := commitCallScan(ctx, s, callScanCommitOptions{"client", "served", revision, cursor}, completedCommitScan(),
						func(ctx context.Context, tx *store.Tx, _ callTraversalDelta) error {
							_, err := tx.Accept(ctx, cursor, nil)
							return err
						})
					results <- outcome{cursor, err}
				}()
			}
			close(start)
			winner, successes, stale := "", 0, 0
			for i := 0; i < 2; i++ {
				result := <-results
				switch {
				case result.err == nil:
					winner = result.cursor
					successes++
				case errors.Is(result.err, store.ErrCallScanStale):
					stale++
				default:
					t.Fatal(result.err)
				}
			}
			if successes != 1 || stale != 1 {
				t.Fatalf("writers: %d success, %d stale", successes, stale)
			}
			s = reopen()
			scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: winner, Revision: revision + 1})
			scanCommitWork(t, s, 1)
			var key string
			if err := s.DB.QueryRow(`SELECT key FROM inbox`).Scan(&key); err != nil || key != winner {
				t.Fatalf("committed work %q, %v; checkpoint winner %q", key, err, winner)
			}
		})
	}
}
