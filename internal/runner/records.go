package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/session"
)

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
	return nil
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
