package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// keptMark prefixes the stored generation of an events file that
// CompressRecords compressed. That file is gone; the one ExpandRecords
// writes in its place holds the same bytes under a new identity, which
// replaces the marked generation.
const keptMark = "kept:"

// sourceTables hold, per session, the identities its reads were bound to.
var sourceTables = []string{"session_io_sources", "session_read_proofs"}

// CompressRecords compresses the records kept in the state directory of
// session id, as its thread is removed (host.CompressKept). A session the
// runner follows, or whose host still runs, is refused: it may append. A
// session on a worker keeps its records there, and one with no state
// directory has none: both are left as they are.
func (r *Runner) CompressRecords(ctx context.Context, id int64) error {
	dir, ok, err := r.recordsDir(ctx, id)
	if err != nil || !ok {
		return err
	}
	r.mu.Lock()
	lv := r.live[id]
	r.mu.Unlock()
	if lv != nil {
		return fmt.Errorf("runner: session %d is still followed: %w", id, session.ErrRefused)
	}
	if r.alive(dir).State == holder.Running {
		return fmt.Errorf("runner: session %d: a host still runs in its state directory: %w", id, session.ErrRefused)
	}
	if err := r.markKept(ctx, id, dir); err != nil {
		return fmt.Errorf("runner: session %d: %w", id, err)
	}
	if err := host.CompressKept(dir); err != nil {
		return fmt.Errorf("runner: session %d: %w", id, err)
	}
	return nil
}

// ExpandRecords puts the records CompressRecords compressed back as they
// were, as a removed thread is reopened: its host and the runner append to
// them again.
func (r *Runner) ExpandRecords(ctx context.Context, id int64) error {
	dir, ok, err := r.recordsDir(ctx, id)
	if err != nil || !ok {
		return err
	}
	if err := host.ExpandKept(dir); err != nil {
		return fmt.Errorf("runner: session %d: %w", id, err)
	}
	if err := r.unmarkKept(ctx, id, dir); err != nil {
		return fmt.Errorf("runner: session %d: %w", id, err)
	}
	return nil
}

// markKept marks, before the events file in dir is compressed, the stored
// reads bound to it, so that unmarkKept can bind them to the file put back
// in its place. A file already compressed is gone and its reads are
// already marked.
func (r *Runner) markKept(ctx context.Context, id int64, dir string) error {
	gen, ok, err := eventsGeneration(ctx, dir)
	if err != nil || !ok || r.Store == nil {
		return err
	}
	return r.Store.Update(ctx, func(tx *store.Tx) error {
		return rebind(ctx, tx, id, keptMark+gen, func(col string) string { return col + "=?" }, gen)
	})
}

// unmarkKept binds the stored reads that markKept marked to the events file
// in dir, which ExpandKept wrote from the compressed copy of the marked one.
func (r *Runner) unmarkKept(ctx context.Context, id int64, dir string) error {
	gen, ok, err := eventsGeneration(ctx, dir)
	if err != nil || !ok || r.Store == nil {
		return err
	}
	return r.Store.Update(ctx, func(tx *store.Tx) error {
		return rebind(ctx, tx, id, gen, func(col string) string { return "substr(" + col + ",1,?)=?" }, len(keptMark), keptMark)
	})
}

// rebind sets to to the handle and the generation of session id's stored
// sources and read proofs that where, given a column, selects.
func rebind(ctx context.Context, tx *store.Tx, id int64, to string, where func(col string) string, args ...any) error {
	for _, table := range sourceTables {
		for _, col := range []string{"handle", "generation"} {
			q := `UPDATE ` + table + ` SET ` + col + `=? WHERE session_id=? AND ` + where(col)
			if _, err := tx.ExecContext(ctx, q, append([]any{to, id}, args...)...); err != nil {
				return err
			}
		}
	}
	return nil
}

// eventsGeneration is the identity of the events file in dir, as the
// session's reads are bound to it, and whether the file is there.
func eventsGeneration(ctx context.Context, dir string) (string, bool, error) {
	s, err := (&machineio.Local{Dir: dir}).Source(ctx, "")
	var re *machineio.ReadError
	if errors.As(err, &re) && re.State == "missing" {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return s.Generation, true, nil
}

// recordsDir is the state directory of session id when it is this
// machine's and is there.
func (r *Runner) recordsDir(ctx context.Context, id int64) (string, bool, error) {
	remote, err := r.isRemote(ctx, id)
	if err != nil {
		return "", false, fmt.Errorf("runner: session %d: %w", id, err)
	}
	if remote {
		return "", false, nil
	}
	dir := StateDir(r.Root, id)
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("runner: %w", err)
	}
	if !st.IsDir() {
		return "", false, fmt.Errorf("runner: session %d: %s is not a directory", id, dir)
	}
	return dir, true, nil
}
