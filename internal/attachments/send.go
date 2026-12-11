package attachments

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// errStorageLimit refuses required copies that the target session has no
// room for. Unlike errCopy it names the limit: StorageLimit tells it apart.
var errStorageLimit error = storageLimit{}

type storageLimit struct{}

func (storageLimit) Error() string {
	return "the session's attachment storage limit (100 MB) is reached and no delivered copy can be removed to make room; nothing was sent"
}
func (storageLimit) StorageLimit() bool   { return true }
func (storageLimit) Is(target error) bool { return target == errCopy }

// added lists the ledger rows one resolution inserted, and so the copies it
// wrote: a copy is removed only through the row that records it.
type added struct {
	manifest int64 // the key's binding row, when this resolution bound it
	rows     []addedRow
}

type addedRow struct {
	id   int64
	path string
}

type claimKey struct {
	sid     int64
	message string
}

// sendClaim holds what the resolutions of one message added while any of
// their inputs may still be taken. A later resolution of the same message
// reuses those rows, so they are removed only when none was taken.
type sendClaim struct {
	holders int
	taken   bool
	own     added
}

func (m *Manager) sessionLock(sid int64) *sync.Mutex {
	v, _ := m.locks.LoadOrStore(sid, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// claim runs with the session lock held, before any other resolution can
// reuse what own lists.
func (m *Manager) claim(sid int64, message string, own added) func(bool) {
	k := claimKey{sid, message}
	m.claimsMu.Lock()
	if m.claims == nil {
		m.claims = make(map[claimKey]*sendClaim)
	}
	c := m.claims[k]
	if c == nil {
		c = &sendClaim{}
		m.claims[k] = c
	}
	c.holders++
	c.own.rows = append(c.own.rows, own.rows...)
	if own.manifest != 0 {
		c.own.manifest = own.manifest
	}
	m.claimsMu.Unlock()
	var once sync.Once
	return func(taken bool) { once.Do(func() { m.release(k, taken) }) }
}

func (m *Manager) release(k claimKey, taken bool) {
	mu := m.sessionLock(k.sid)
	mu.Lock()
	defer mu.Unlock()
	m.claimsMu.Lock()
	c := m.claims[k]
	c.taken = c.taken || taken
	c.holders--
	if c.holders > 0 {
		m.claimsMu.Unlock()
		return
	}
	delete(m.claims, k)
	m.claimsMu.Unlock()
	if c.taken {
		return
	}
	root, err := m.directory(k.sid)
	if err != nil {
		return
	}
	defer root.Close()
	m.discard(root, k.sid, k.message, c.own)
}

// discard removes what one message's resolutions added and nothing else:
// only rows they inserted that were never given, and only copies such a row
// records whose file is still that copy. A file without a row of this message
// is never touched, and anything uncertain is kept with its row.
func (m *Manager) discard(r *os.Root, sid int64, message string, own added) {
	if own.manifest == 0 && len(own.rows) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	kept := false
	for i := len(own.rows) - 1; i >= 0; i-- {
		row := own.rows[i]
		var given bool
		var path string
		err := m.Store.DB.QueryRowContext(ctx, `SELECT given,path FROM input_attachments WHERE id=? AND session_id=? AND message=?`, row.id, sid, message).Scan(&given, &path)
		if err != nil || given || path != row.path {
			kept = true
			continue
		}
		if path != "" {
			// prune checks the file against this row's identity and digest
			// after isolating it, and preserves it when they differ.
			if err := m.prune(ctx, r, sid, filepath.Base(path)); err != nil {
				kept = true
				continue
			}
		}
		res, err := m.Store.DB.ExecContext(ctx, `DELETE FROM input_attachments WHERE id=? AND given=0`, row.id)
		if n, _ := rowsAffected(res, err); n != 1 {
			kept = true
		}
	}
	if !kept && own.manifest != 0 {
		m.Store.DB.ExecContext(ctx, `DELETE FROM input_attachments WHERE id=? AND session_id=? AND message=? AND ordinal=-1`, own.manifest, sid, message)
	}
}

func rowsAffected(res interface{ RowsAffected() (int64, error) }, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
