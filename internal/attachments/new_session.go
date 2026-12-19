package attachments

import (
	"context"
	"errors"
	"io"
	"math"
)

var errOccupiedArea = errors.New("unregistered attachment state occupies this session number")

// CheckNewSession refuses reuse of unregistered attachment state. In
// particular, an interrupted or unsupported rollback relocation must not
// expose an older scope's copies to a new session with the same number.
func CheckNewSession(root string, sid int64) error {
	if sid <= 0 {
		return errCopy
	}
	m := &Manager{Root: root}
	dir, err := m.directory(sid)
	if err != nil {
		return errCopy
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return errCopy
	}
	defer f.Close()
	entries, err := f.ReadDir(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return errCopy
	}
	if len(entries) != 0 {
		return errOccupiedArea
	}
	return nil
}

func (m *Manager) CheckNewSession(ctx context.Context, sid int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return CheckNewSession(m.Root, sid)
}

// FreshSessionID is called while the new session's insert transaction excludes
// other allocators. Skipping retained state preserves it without blocking all
// later session creation or granting it to another scope. The caller updates
// its still-unpublished row's primary key before making any references to it.
func FreshSessionID(ctx context.Context, root string, sid int64) (int64, error) {
	for range 128 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		err := CheckNewSession(root, sid)
		if err == nil {
			return sid, nil
		}
		if !errors.Is(err, errOccupiedArea) || sid == math.MaxInt64 {
			return 0, err
		}
		sid++
	}
	return 0, errCopy
}

func (m *Manager) FreshSessionID(ctx context.Context, sid int64) (int64, error) {
	return FreshSessionID(ctx, m.Root, sid)
}
