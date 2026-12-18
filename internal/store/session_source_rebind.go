package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// ErrSourceRebindRefused is wrapped by every refusal of RebindSessionSource:
// the stored rows are not the ones the caller expected, the session is not
// a local one, or the request itself is malformed. Nothing was changed.
var ErrSourceRebindRefused = errors.New("store: session source rebind refused")

// SourceIdentity is what session I/O stores to name the file behind a
// session source: its handle and generation.
type SourceIdentity struct {
	Handle, Generation string
}

// RetainedRead is one persisted session_reads row of the rebound path, with
// its read proof as stored; Proof is nil for a read that has no proof row.
type RetainedRead struct {
	N          int64
	Start, End int64
	Proof      *RetainedProof
}

// RetainedProof is one persisted session_read_proofs row.
type RetainedProof struct {
	Digest string
	Source SourceIdentity
}

// SourceRebind asks to rename one local session source. Old is the identity
// the source row must hold now, Reads every read of Path the session has
// (in any order), and New the replacement identity the caller has verified
// against those reads. The store trusts New as given: it reads no file.
type SourceRebind struct {
	Session int64
	Path    string
	Old     SourceIdentity
	Reads   []RetainedRead
	New     SourceIdentity
}

// RebindSessionSource moves one local session source, and every read proof
// of its path that names the old identity, to the new identity, as one
// step. It first compares the session's machine, the source row and the
// complete set of reads and proofs of the path with what r expects, and
// refuses on any difference. Offsets, digests, read order, events and
// other sessions are not touched; a proof of the path that names another
// identity keeps it.
//
// Its writes are undone when it returns an error, even if the caller goes
// on to commit tx. A repeated or concurrent request names an identity that
// is no longer stored and is refused, so it cannot replace a newer one.
func (tx *Tx) RebindSessionSource(ctx context.Context, r SourceRebind) (err error) {
	if err := r.check(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SAVEPOINT session_source_rebind`); err != nil {
		return fmt.Errorf("store: rebind session source: %w", err)
	}
	defer func() {
		if err == nil {
			if _, err = tx.ExecContext(ctx, `RELEASE session_source_rebind`); err == nil {
				return
			}
			err = fmt.Errorf("store: rebind session source: %w", err)
		}
		err = errors.Join(err, tx.undoRebind(ctx))
	}()
	proofs, err := tx.compareRebind(ctx, r)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE session_io_sources SET handle=?, generation=?
		WHERE session_id=? AND path=? AND handle=? AND generation=?`,
		r.New.Handle, r.New.Generation, r.Session, r.Path, r.Old.Handle, r.Old.Generation)
	if err := affected(res, err, 1); err != nil {
		return fmt.Errorf("store: rebind session source: %w", err)
	}
	res, err = tx.ExecContext(ctx, `UPDATE session_read_proofs SET handle=?, generation=?
		WHERE session_id=? AND handle=? AND generation=?
		AND n IN (SELECT n FROM session_reads WHERE session_id=? AND path=?)`,
		r.New.Handle, r.New.Generation, r.Session, r.Old.Handle, r.Old.Generation, r.Session, r.Path)
	if err := affected(res, err, proofs); err != nil {
		return fmt.Errorf("store: rebind session source proofs: %w", err)
	}
	return nil
}

// undoRebind drops the writes made since the savepoint. It does not use
// ctx's deadline or cancellation: a ctx that ended between the two updates
// must not leave the caller a committable half rebind. If the savepoint
// cannot be rolled back, it rolls back the whole transaction, so a later
// commit fails instead of keeping part of the rebind.
func (tx *Tx) undoRebind(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	if _, err := tx.ExecContext(ctx, `ROLLBACK TO session_source_rebind`); err != nil {
		_, aerr := tx.ExecContext(ctx, `ROLLBACK`)
		return errors.Join(fmt.Errorf("store: undo session source rebind: %w", err), aerr)
	}
	if _, err := tx.ExecContext(ctx, `RELEASE session_source_rebind`); err != nil {
		return fmt.Errorf("store: undo session source rebind: %w", err)
	}
	return nil
}

func (r SourceRebind) check() error {
	refuse := func(why string) error { return fmt.Errorf("%w: %s", ErrSourceRebindRefused, why) }
	switch {
	case r.Session <= 0:
		return refuse("no session")
	case r.Old.Handle == "" || r.Old.Generation == "":
		return refuse("no old identity")
	case r.New.Handle == "" || r.New.Generation == "":
		return refuse("no replacement identity")
	case r.New == r.Old:
		return refuse("replacement identity is the old one")
	}
	seen := map[int64]bool{}
	for _, rd := range r.Reads {
		if seen[rd.N] {
			return refuse(fmt.Sprintf("read %d expected twice", rd.N))
		}
		seen[rd.N] = true
	}
	return nil
}

// compareRebind checks every stored fact r depends on and returns how many
// proofs name the old identity.
func (tx *Tx) compareRebind(ctx context.Context, r SourceRebind) (int64, error) {
	refuse := func(format string, a ...any) error {
		return fmt.Errorf("%w: session %d source %q: %s", ErrSourceRebindRefused, r.Session, r.Path, fmt.Sprintf(format, a...))
	}
	var machine string
	err := tx.QueryRowContext(ctx, `SELECT t.machine FROM sessions s JOIN threads t ON t.id=s.thread_id WHERE s.id=?`, r.Session).Scan(&machine)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, refuse("no such session")
	} else if err != nil {
		return 0, err
	}
	if machine != LocalMachine {
		return 0, refuse("session runs on machine %q, not the local one", machine)
	}
	var stored SourceIdentity
	err = tx.QueryRowContext(ctx, `SELECT handle, generation FROM session_io_sources WHERE session_id=? AND path=?`, r.Session, r.Path).Scan(&stored.Handle, &stored.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, refuse("no such source")
	} else if err != nil {
		return 0, err
	}
	if stored != r.Old {
		return 0, refuse("stored identity %+v is not the expected %+v", stored, r.Old)
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.n, r.start, r.end, p.digest, p.handle, p.generation
		FROM session_reads r LEFT JOIN session_read_proofs p ON p.session_id=r.session_id AND p.n=r.n
		WHERE r.session_id=? AND r.path=? ORDER BY r.n`, r.Session, r.Path)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var got []RetainedRead
	for rows.Next() {
		var rd RetainedRead
		var digest, handle, generation *string
		if err := rows.Scan(&rd.N, &rd.Start, &rd.End, &digest, &handle, &generation); err != nil {
			return 0, err
		}
		if digest != nil {
			rd.Proof = &RetainedProof{Digest: *digest, Source: SourceIdentity{Handle: *handle, Generation: *generation}}
		}
		got = append(got, rd)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	want := slices.Clone(r.Reads)
	slices.SortFunc(want, func(a, b RetainedRead) int { return cmp.Compare(a.N, b.N) })
	if !slices.EqualFunc(got, want, sameRead) {
		return 0, refuse("stored reads and proofs differ from the expected set")
	}
	var proofs int64
	for _, rd := range got {
		if rd.Proof != nil && rd.Proof.Source == r.Old {
			proofs++
		}
	}
	if proofs == 0 {
		return 0, refuse("no retained proof names the old identity")
	}
	return proofs, nil
}

func sameRead(a, b RetainedRead) bool {
	if a.N != b.N || a.Start != b.Start || a.End != b.End || (a.Proof == nil) != (b.Proof == nil) {
		return false
	}
	return a.Proof == nil || *a.Proof == *b.Proof
}

func affected(res sql.Result, err error, want int64) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != want {
		return fmt.Errorf("%d rows changed, not %d", n, want)
	}
	return nil
}
