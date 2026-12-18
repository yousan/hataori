package chat

import (
	"bytes"
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/yousan/hataori/internal/store"
)

// These tests stop a child process with os.Exit, which runs no defers, closes
// no store and leaves any open SQLite write transaction behind. The parent
// then reopens the same disposable store and checks what survived.

const (
	exitScanRootEnv   = "HATAORI_TEST_CALL_SCAN_EXIT_ROOT"
	exitScanPointEnv  = "HATAORI_TEST_CALL_SCAN_EXIT_POINT"
	exitScanCommitEnv = "HATAORI_TEST_CALL_SCAN_EXIT_COMMIT"

	// Exit points, and the exit code that proves the child reached each.
	exitScanApply      = "apply"      // in apply, after its work is written
	exitScanCheckpoint = "checkpoint" // while the checkpoint row is written
	exitScanReturned   = "returned"   // after the commit returned nil

	exitScanWorkKey   = "scan-work"
	exitScanChildWait = 60 * time.Second
)

var exitScanCodes = map[string]int{exitScanApply: 81, exitScanCheckpoint: 82, exitScanReturned: 83}

type exitScanCommitFunc func(context.Context, *store.Store, callScanCommitOptions, callScanResult,
	func(context.Context, *store.Tx, callTraversalDelta) error) error

// The controls split work and checkpoint into two transactions, in each order.
// They compile against the same callback contract and must fail the paired
// durability assertion at an exit point between their two commits.
var exitScanCommits = map[string]exitScanCommitFunc{
	"real": commitCallScan,
	"work-first": func(ctx context.Context, s *store.Store, o callScanCommitOptions, scan callScanResult,
		apply func(context.Context, *store.Tx, callTraversalDelta) error) error {
		if err := s.Update(ctx, func(tx *store.Tx) error { return apply(ctx, tx, scan.References) }); err != nil {
			return err
		}
		return s.Update(ctx, func(tx *store.Tx) error {
			return tx.AdvanceCallScan(ctx, o.Client, o.Channel, o.Revision, o.NextCursor)
		})
	},
	"checkpoint-first": func(ctx context.Context, s *store.Store, o callScanCommitOptions, scan callScanResult,
		apply func(context.Context, *store.Tx, callTraversalDelta) error) error {
		err := s.Update(ctx, func(tx *store.Tx) error {
			return tx.AdvanceCallScan(ctx, o.Client, o.Channel, o.Revision, o.NextCursor)
		})
		if err != nil {
			return err
		}
		return s.Update(ctx, func(tx *store.Tx) error { return apply(ctx, tx, scan.References) })
	},
}

var exitScanOptions = callScanCommitOptions{Client: "client", Channel: "served", Revision: 1, NextCursor: "next"}

var (
	exitScanOld  = store.CallScanCheckpoint{Cursor: "old", Revision: 1}
	exitScanNext = store.CallScanCheckpoint{Cursor: "next", Revision: 2}
)

// TestCallScanProcessExitChildHelper is the child half; it does nothing unless
// a parent below starts it. Every path that does not reach the requested exit
// point ends in a failure or a skip, whose exit codes the parent refuses.
func TestCallScanProcessExitChildHelper(t *testing.T) {
	root, point, mode := os.Getenv(exitScanRootEnv), os.Getenv(exitScanPointEnv), os.Getenv(exitScanCommitEnv)
	if root == "" {
		t.Skip("child half of TestCallScanProcessExit")
	}
	code, ok := exitScanCodes[point]
	commit := exitScanCommits[mode]
	if !ok || commit == nil {
		t.Fatalf("unknown exit point %q or commit %q", point, mode)
	}
	ctx := context.Background()
	if point == exitScanCheckpoint {
		// Registered before the store opens its only connection.
		sqlite.MustRegisterScalarFunction("hataori_test_call_scan_exit", 0,
			func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
				os.Exit(code)
				return nil, nil
			})
	}
	s, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if point == exitScanCheckpoint {
		// A TEMP trigger lives only on this connection, so nothing of it is
		// left in the database file for the parent to see.
		if _, err := s.DB.ExecContext(ctx, `CREATE TEMP TRIGGER call_scan_exit BEFORE UPDATE ON main.chat_call_scans
			BEGIN SELECT hataori_test_call_scan_exit(); END`); err != nil {
			t.Fatal(err)
		}
	}
	err = commit(ctx, s, exitScanOptions, completedCommitScan(), func(ctx context.Context, tx *store.Tx, _ callTraversalDelta) error {
		accepted, err := tx.Accept(ctx, exitScanWorkKey, []byte("authorized result"))
		if err != nil || !accepted {
			return fmt.Errorf("accept: %v, %w", accepted, err)
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE key = ?`, exitScanWorkKey).Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("work not written in transaction: %d, %w", n, err)
		}
		if point == exitScanApply {
			os.Exit(code)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if point == exitScanReturned {
		os.Exit(code)
	}
	t.Fatalf("exit point %q was not reached", point)
}

func TestCallScanProcessExit(t *testing.T) {
	for _, tc := range []struct {
		name, point, commit string
		committed           bool // whether the paired work and checkpoint survive
		control             bool // the paired assertion must fail
	}{
		{"before-commit/in-apply", exitScanApply, "real", false, false},
		{"before-commit/at-checkpoint", exitScanCheckpoint, "real", false, false},
		{"after-commit", exitScanReturned, "real", true, false},
		{"control/work-first", exitScanCheckpoint, "work-first", false, true},
		{"control/checkpoint-first", exitScanApply, "checkpoint-first", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			sentinel := seedExitScan(t, root)
			runExitScanChild(t, root, tc.point, tc.commit)

			s, err := store.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			})
			// The parent seeded the other rows itself and must see them
			// untouched, controls included: their failure is the split alone.
			if got := exitScanSentinel(t, s); !reflect.DeepEqual(got, sentinel) {
				t.Fatalf("unrelated rows changed:\n got %q\nwant %q", got, sentinel)
			}
			err = exitScanPaired(t, s, tc.committed)
			if tc.control {
				if err == nil {
					t.Fatal("split-transaction control passed the paired durability assertion")
				}
				t.Logf("control fails as required: %v", err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !tc.committed {
				return
			}
			// Replay the old revision: the guard refuses it before any second
			// accepted work, even under a key the first commit did not use.
			replayed := false
			err = commitCallScan(context.Background(), s, exitScanOptions, completedCommitScan(),
				func(ctx context.Context, tx *store.Tx, _ callTraversalDelta) error {
					replayed = true
					_, err := tx.Accept(ctx, exitScanWorkKey+"-replay", []byte("second result"))
					return err
				})
			if !errors.Is(err, store.ErrCallScanStale) || !replayed {
				t.Fatalf("replay of the old revision: err=%v callback=%v", err, replayed)
			}
			if err := exitScanPaired(t, s, true); err != nil {
				t.Fatalf("after replay: %v", err)
			}
			if got := exitScanSentinel(t, s); !reflect.DeepEqual(got, sentinel) {
				t.Fatalf("unrelated rows changed by replay:\n got %q\nwant %q", got, sentinel)
			}
		})
	}
}

// seedExitScan writes the served checkpoint, a neighbouring checkpoint per
// key half, ordinary chat cursors and an unrelated inbox row, then closes the
// store so the child opens the file alone. It returns the unrelated rows.
func seedExitScan(t *testing.T, root string) []string {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(ctx, func(tx *store.Tx) error {
		for _, key := range [][2]string{{"client", "served"}, {"other", "served"}, {"client", "other"}} {
			cursor := "neighbour"
			if key == [2]string{"client", "served"} {
				cursor = exitScanOld.Cursor
			}
			if err := tx.AdvanceCallScan(ctx, key[0], key[1], 0, cursor); err != nil {
				return err
			}
		}
		_, err := tx.Accept(ctx, "sentinel", []byte("unrelated"))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO chat_cursors VALUES ('client', 73)`,
		`INSERT INTO chat_inbound VALUES ('client', 'served', '', 'ordinary', 12)`,
		`INSERT INTO chat_inbound VALUES ('client', 'served', 'thread', 'thread-cursor', 13)`,
	} {
		if _, err := s.DB.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	sentinel := exitScanSentinel(t, s)
	if err := exitScanPaired(t, s, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return sentinel
}

// exitScanSentinel lists every row the scan commit must not touch.
func exitScanSentinel(t *testing.T, s *store.Store) []string {
	t.Helper()
	var out []string
	for _, query := range []string{
		`SELECT * FROM chat_cursors ORDER BY client`,
		`SELECT * FROM chat_inbound ORDER BY client, channel, thread`,
		`SELECT * FROM chat_call_scans WHERE NOT (client = 'client' AND channel = 'served') ORDER BY client, channel`,
		`SELECT * FROM inbox WHERE key NOT LIKE 'scan-work%' ORDER BY key`,
	} {
		rows, err := s.DB.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%q", values))
			n++
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatalf("no sentinel rows for %s", query)
		}
	}
	return out
}

// exitScanPaired is the paired durability assertion: the accepted work and
// the served checkpoint are either both committed or both absent.
func exitScanPaired(t *testing.T, s *store.Store, committed bool) error {
	t.Helper()
	var work int
	if err := s.DB.QueryRow(`SELECT count(*) FROM inbox WHERE key LIKE 'scan-work%'`).Scan(&work); err != nil {
		t.Fatal(err)
	}
	cp, err := s.CallScan(context.Background(), exitScanOptions.Client, exitScanOptions.Channel)
	if err != nil {
		t.Fatal(err)
	}
	wantWork, wantCP := 0, exitScanOld
	if committed {
		wantWork, wantCP = 1, exitScanNext
	}
	if work != wantWork || cp != wantCP {
		return fmt.Errorf("accepted work %d with checkpoint %+v; want %d with %+v", work, cp, wantWork, wantCP)
	}
	return nil
}

// runExitScanChild runs the helper in a fresh test process and requires the
// exit code of the requested point; a skip, pass, failure, signal or timeout
// is refused. The child is killed and reaped within a bound in every case.
func runExitScanChild(t *testing.T, root, point, commit string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), exitScanChildWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0],
		"-test.run=^TestCallScanProcessExitChildHelper$", "-test.count=1", "-test.v",
		"-test.timeout="+(exitScanChildWait-10*time.Second).String())
	cmd.Env = append(os.Environ(), exitScanRootEnv+"="+root, exitScanPointEnv+"="+point, exitScanCommitEnv+"="+commit)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("child did not exit within %v: %v\n%s", exitScanChildWait, err, output.String())
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Exited() || exit.ExitCode() != exitScanCodes[point] {
		t.Fatalf("child exit %v; want code %d at %q\n%s", err, exitScanCodes[point], point, output.String())
	}
	if strings.Contains(output.String(), "--- SKIP") {
		t.Fatalf("child helper skipped\n%s", output.String())
	}
}
