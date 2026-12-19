package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// SessionSourceSnapshot owns the stored identity and complete read/proof set
// for one local session source. Missing proofs and proofs of historical
// identities are retained; this is not evidence of complete digest coverage.
type SessionSourceSnapshot struct {
	Session int64
	Path    string
	Source  SourceIdentity
	Reads   []RetainedRead
}

// ReadSessionSource returns normalized store facts from one read transaction,
// in read order. Path is the exact stored source name (empty for session
// events); it is never resolved or opened. The caller must establish coverage,
// verify and pin the file, and compare these facts again when rebinding it.
// Every error returns nil, never a partially usable snapshot.
func (s *Store) ReadSessionSource(ctx context.Context, session int64, path string) (*SessionSourceSnapshot, error) {
	if session <= 0 || strings.ContainsRune(path, '\x00') {
		return nil, fmt.Errorf("store: read session source: invalid session or path")
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("store: read session source: %w", err)
	}
	defer tx.Rollback()
	result := &SessionSourceSnapshot{Session: session, Path: path}
	var machine string
	err = tx.QueryRowContext(ctx, `SELECT t.machine, src.handle, src.generation
		FROM sessions s JOIN threads t ON t.id=s.thread_id
		JOIN session_io_sources src ON src.session_id=s.id
		WHERE s.id=? AND src.path=?`, session, path).Scan(&machine, &result.Source.Handle, &result.Source.Generation)
	if err != nil {
		return nil, fmt.Errorf("store: read session source identity: %w", err)
	}
	if machine != LocalMachine {
		return nil, fmt.Errorf("store: read session source: session is not local")
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.n, r.start, r.end, p.digest, p.handle, p.generation
		FROM session_reads r LEFT JOIN session_read_proofs p ON p.session_id=r.session_id AND p.n=r.n
		WHERE r.session_id=? AND r.path=? ORDER BY r.n`, session, path)
	if err != nil {
		return nil, fmt.Errorf("store: read session source rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var rd RetainedRead
		var digest, handle, generation *string
		if err := rows.Scan(&rd.N, &rd.Start, &rd.End, &digest, &handle, &generation); err != nil {
			return nil, fmt.Errorf("store: scan session source read: %w", err)
		}
		if digest != nil {
			rd.Proof = &RetainedProof{Digest: *digest, Source: SourceIdentity{Handle: *handle, Generation: *generation}}
		}
		result.Reads = append(result.Reads, rd)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read session source rows: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("store: close session source rows: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: finish session source snapshot: %w", err)
	}
	return result, nil
}
