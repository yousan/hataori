package attachments

import (
	"context"
	"errors"
	"io"
)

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
		return errCopy
	}
	return nil
}

func (m *Manager) CheckNewSession(ctx context.Context, sid int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return CheckNewSession(m.Root, sid)
}
