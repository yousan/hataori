package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// These are normalized callback fixtures, not captured service output or live
// call admission. Each accepted row stands for isolated, already-authorized work.
func transactionScan(t *testing.T) callScanResult {
	t.Helper()
	steps := append(scanReaderPrefix(), callScanStep{threads: true}, callScanStep{threads: true})
	scan := scanReaderScript(t, scanReaderOptions(), steps)
	assertScanStatus(t, scan, "exhausted", false)
	return scan
}

func transactionReferences() callTraversalDelta {
	conv := surface.Conversation{Channel: "served", Thread: "a"}
	return callTraversalDelta{
		Candidates: []surface.Conversation{conv},
		Messages:   []surface.MessageRef{{Conv: conv, ID: "one"}},
	}
}

func transactionWork(t *testing.T, calls *int) func(context.Context, *store.Tx, callTraversalDelta) error {
	t.Helper()
	return func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
		*calls++
		if !reflect.DeepEqual(refs, transactionReferences()) {
			return fmt.Errorf("transaction references = %+v; want %+v", refs, transactionReferences())
		}
		data, err := json.Marshal(refs)
		if err != nil {
			return err
		}
		// Different keys prevent inbox idempotency from hiding a lost revision
		// guard: a replay must roll back its new row, not deduplicate it.
		accepted, err := tx.Accept(ctx, fmt.Sprintf("transaction-work-%d", *calls), data)
		if err == nil && !accepted {
			return errors.New("fixture work unexpectedly deduplicated")
		}
		return err
	}
}

func transactionDurableWork(t *testing.T, s *store.Store) {
	t.Helper()
	scanCommitWork(t, s, 1)
	var key string
	var data []byte
	if err := s.DB.QueryRow(`SELECT key, data FROM inbox`).Scan(&key, &data); err != nil {
		t.Fatal(err)
	}
	var refs callTraversalDelta
	if err := json.Unmarshal(data, &refs); err != nil {
		t.Fatal(err)
	}
	if key != "transaction-work-1" || !reflect.DeepEqual(refs, transactionReferences()) {
		t.Fatalf("durable work = %q %+v", key, refs)
	}
}

func TestCallScanTransactionCommitsOnceAfterReopen(t *testing.T) {
	for _, revision := range []int64{0, 1} {
		t.Run(fmt.Sprint(revision), func(t *testing.T) {
			ctx := context.Background()
			s, reopen := newScanCommitStore(t)
			if revision == 1 {
				seedScanCommit(t, s)
			}
			neighbours := []struct {
				client, channel string
				checkpoint      store.CallScanCheckpoint
			}{
				{"other-client", "served", store.CallScanCheckpoint{Cursor: "client-progress", Revision: 1}},
				{"client", "other-channel", store.CallScanCheckpoint{Cursor: "channel-progress", Revision: 2}},
			}
			for _, neighbour := range neighbours {
				for r := int64(0); r < neighbour.checkpoint.Revision; r++ {
					err := s.Update(ctx, func(tx *store.Tx) error {
						return tx.AdvanceCallScan(ctx, neighbour.client, neighbour.channel, r, neighbour.checkpoint.Cursor)
					})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			before, err := s.CallScan(ctx, "client", "served")
			if err != nil || before.Revision != revision {
				t.Fatalf("pre-scan checkpoint = %+v, %v", before, err)
			}
			scan := transactionScan(t)
			options := callScanCommitOptions{"client", "served", before.Revision, "opaque-next"}
			calls := 0
			apply := transactionWork(t, &calls)
			if err := commitCallScan(ctx, s, options, scan, apply); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatalf("callback calls = %d; want 1", calls)
			}
			s = reopen()
			want := store.CallScanCheckpoint{Cursor: options.NextCursor, Revision: revision + 1}
			scanCommitCheckpoint(t, s, "client", "served", want)
			transactionDurableWork(t, s)
			// Reuse the reader's actual result and old revision after restart.
			err = commitCallScan(ctx, s, options, scan, apply)
			s = reopen()
			transactionDurableWork(t, s)
			scanCommitCheckpoint(t, s, "client", "served", want)
			for _, neighbour := range neighbours {
				scanCommitCheckpoint(t, s, neighbour.client, neighbour.channel, neighbour.checkpoint)
			}
			if !errors.Is(err, store.ErrCallScanStale) {
				t.Fatalf("replayed old revision: %v; want stale", err)
			}
		})
	}
}

func TestCallScanTransactionIncompleteReaderDoesNotCommit(t *testing.T) {
	for _, kind := range []string{"late-refusal", "cancellation", "thread-bound", "message-bound"} {
		t.Run(kind, func(t *testing.T) {
			s, reopen := newScanCommitStore(t)
			seedScanCommit(t, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			options := scanReaderOptions()
			steps := scanReaderPrefix()
			var scan callScanResult
			switch kind {
			case "late-refusal":
				steps = append(steps, callScanStep{threads: true, deny: true})
				scan = scanReaderScript(t, options, steps)
				assertScanStatus(t, scan, "authorization", true)
			case "thread-bound":
				options.Threads = 1
				scan = scanReaderScript(t, options, steps)
				assertScanStatus(t, scan, "thread_budget", false)
			case "message-bound":
				options.Messages = 1
				steps[1].messagePage.Before = "more"
				scan = scanReaderScript(t, options, steps)
				assertScanStatus(t, scan, "message_budget", false)
			case "cancellation":
				// Cancel on the next authorization, after an earlier page and
				// message were read. No read may follow this cancellation.
				authorized, reads := 0, 0
				callbacks := callScanCallbacks{
					Authorize: func(context.Context, callTraversalRead) error {
						authorized++
						if authorized == 3 {
							cancel()
						}
						return nil
					},
					ListThreads: func(context.Context, string, surface.ThreadQuery) (surface.ThreadPage, error) {
						reads++
						if reads != 1 || authorized != 1 {
							t.Fatal("unexpected thread read after cancellation")
						}
						return steps[0].threadPage, nil
					},
					ReadMessages: func(context.Context, surface.Conversation, surface.MessageQuery) (surface.MessagePage, error) {
						reads++
						if reads != 2 || authorized != 2 {
							t.Fatal("unexpected message read")
						}
						return steps[1].messagePage, nil
					},
				}
				var err error
				scan, err = readCallScan(ctx, options, callbacks)
				if err != nil || reads != 2 || authorized != 3 {
					t.Fatalf("cancelled scan: reads=%d authorizations=%d err=%v", reads, authorized, err)
				}
				assertScanStatus(t, scan, "cancelled", true)
			}
			called := false
			// A fresh context makes cancellation exercise the reader's result
			// guard too, rather than only commitCallScan's context check.
			err := commitCallScan(context.Background(), s, callScanCommitOptions{"client", "served", 1, "next"}, scan,
				func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
					called = true
					return scanCommitWrite(ctx, tx, refs)
				})
			s = reopen()
			scanCommitWork(t, s, 0)
			scanCommitCheckpoint(t, s, "client", "served", store.CallScanCheckpoint{Cursor: "old", Revision: 1})
			if err == nil || called {
				t.Fatalf("incomplete reader committed: err=%v callback=%v", err, called)
			}
		})
	}
}

func TestCallScanTransactionFailuresRollBackAfterReopen(t *testing.T) {
	for _, kind := range []string{"write", "checkpoint", "stale"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s, reopen := newScanCommitStore(t)
			seedScanCommit(t, s)
			before, err := s.CallScan(ctx, "client", "served")
			if err != nil {
				t.Fatal(err)
			}
			scan := transactionScan(t)
			want := before
			switch kind {
			case "write":
				_, err = s.DB.Exec(`CREATE TRIGGER refuse_fixture_write BEFORE INSERT ON inbox
					WHEN NEW.key = 'refused-work' BEGIN SELECT RAISE(ABORT, 'fixture write refused'); END`)
			case "checkpoint":
				_, err = s.DB.Exec(`CREATE TRIGGER refuse_fixture_checkpoint BEFORE UPDATE ON chat_call_scans
					BEGIN SELECT RAISE(ABORT, 'fixture checkpoint refused'); END`)
			case "stale":
				// A competing transaction advances after this reader's snapshot.
				err = s.Update(ctx, func(tx *store.Tx) error {
					return tx.AdvanceCallScan(ctx, "client", "served", before.Revision, "competitor")
				})
				want = store.CallScanCheckpoint{Cursor: "competitor", Revision: before.Revision + 1}
			}
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			write := transactionWork(t, &calls)
			err = commitCallScan(ctx, s, callScanCommitOptions{"client", "served", before.Revision, "next"}, scan,
				func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
					if err := write(ctx, tx, refs); err != nil {
						return err
					}
					if kind == "write" {
						_, err := tx.Accept(ctx, "refused-work", nil)
						return err
					}
					return nil
				})
			s = reopen()
			scanCommitWork(t, s, 0)
			scanCommitCheckpoint(t, s, "client", "served", want)
			if err == nil || calls != 1 {
				t.Fatalf("failure transaction: err=%v callback calls=%d", err, calls)
			}
			if kind == "stale" && !errors.Is(err, store.ErrCallScanStale) {
				t.Fatalf("competing revision: %v; want stale", err)
			}
		})
	}
}
