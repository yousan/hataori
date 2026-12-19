package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

const (
	callScanKeyLimit    = 512
	callScanCursorLimit = 4096
)

var callScanMigration = Migration{Name: "chat_call_scans", Up: execAll(
	`CREATE TABLE chat_call_scans (
 client TEXT NOT NULL CHECK(length(CAST(client AS BLOB)) BETWEEN 1 AND 512),
 channel TEXT NOT NULL CHECK(length(CAST(channel AS BLOB)) BETWEEN 1 AND 512),
 cursor TEXT NOT NULL CHECK(length(CAST(cursor AS BLOB)) <= 4096),
 revision INTEGER NOT NULL CHECK(revision > 0 AND typeof(revision) = 'integer'),
 PRIMARY KEY(client, channel)
 )`,
)}

// CallScanCheckpoint is private catch-up progress, independent of message and
// event cursors. Cursor is opaque metadata, never a message, author or credential.
// Revision zero means no checkpoint has been committed yet.
type CallScanCheckpoint struct {
	Cursor   string
	Revision int64
}

var (
	ErrCallScanStale   = errors.New("store: stale call-scan checkpoint")
	errCallScanInvalid = errors.New("store: invalid call-scan metadata")
)

func validCallScanKey(client, channel string) bool {
	return len(client) > 0 && len(client) <= callScanKeyLimit && len(channel) > 0 && len(channel) <= callScanKeyLimit
}

// CallScan reads committed progress. An absent row returns the zero checkpoint.
func (s *Store) CallScan(ctx context.Context, client, channel string) (CallScanCheckpoint, error) {
	return readCallScan(ctx, s.DB, client, channel)
}

// CallScan reads progress within the caller's transaction.
func (tx *Tx) CallScan(ctx context.Context, client, channel string) (CallScanCheckpoint, error) {
	return readCallScan(ctx, tx, client, channel)
}

func readCallScan(ctx context.Context, q querier, client, channel string) (CallScanCheckpoint, error) {
	if !validCallScanKey(client, channel) {
		return CallScanCheckpoint{}, errCallScanInvalid
	}
	var p CallScanCheckpoint
	err := q.QueryRowContext(ctx, `SELECT cursor, revision FROM chat_call_scans WHERE client = ? AND channel = ?`, client, channel).Scan(&p.Cursor, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return CallScanCheckpoint{}, nil
	}
	return p, err
}

// AdvanceCallScan compares expected with the current revision and increments it.
// The caller must process the covered work successfully before advancing, and
// return any error, including ErrCallScanStale, from the Update callback so
// processing and progress commit together. Invalid metadata errors are also
// propagated; callers must not treat a refused advance as successful work.
// Even an unchanged or empty cursor advances the revision; cursors are never
// ordered or interpreted here. Metadata values are not included in errors.
func (tx *Tx) AdvanceCallScan(ctx context.Context, client, channel string, expected int64, cursor string) error {
	if !validCallScanKey(client, channel) || len(cursor) > callScanCursorLimit || expected < 0 || expected == math.MaxInt64 {
		return errCallScanInvalid
	}
	var res sql.Result
	var err error
	if expected == 0 {
		res, err = tx.ExecContext(ctx, `INSERT INTO chat_call_scans (client, channel, cursor, revision) VALUES (?, ?, ?, 1) ON CONFLICT(client, channel) DO NOTHING`, client, channel, cursor)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE chat_call_scans SET cursor = ?, revision = revision + 1 WHERE client = ? AND channel = ? AND revision = ?`, cursor, client, channel, expected)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCallScanStale
	}
	return nil
}
