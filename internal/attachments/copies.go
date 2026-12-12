package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"github.com/yousan/hataori/internal/control"
)

var errCopy = errors.New("attachment copies could not be verified or stored; nothing was sent")

// FullError refuses file copies because a session's attachment storage is at
// its limit. Its text is for whoever asked for the files to be handed over.
type FullError struct {
	// Origin: the sending session's storage, which holds the snapshots of
	// its handoffs and the copies kept after its failed starts.
	Origin bool
}

func (e *FullError) Error() string {
	if e.Origin {
		return fmt.Sprintf("the sending session's attachment storage limit (%d MB) is reached: files of its handoffs that a pending proposal or an undelivered input still needs, and copies kept for recovery after a failed start, count against it until that session is replaced; nothing was sent", SessionLimit>>20)
	}
	return fmt.Sprintf("the receiving session's attachment storage limit (%d MB) is reached; nothing was sent", SessionLimit>>20)
}

// StorageLimit marks a refusal for a full attachment storage, for callers
// that cannot name this type. It refuses required copies that no session
// room can be made for, and unlike errCopy it names the limit.
func (*FullError) StorageLimit() bool { return true }

func (e *FullError) Unwrap() error { return errCopy }

type manifestItem struct {
	Name   string
	Size   int
	SHA256 string
}

// bindManifest returns the id of the binding row when this call inserted it,
// or 0 when the key was bound before.
func bindManifest(ctx context.Context, db ledger, sid int64, key, digest string) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO input_attachments(session_id,message,ordinal,name) VALUES(?,?,-1,?) ON CONFLICT DO NOTHING`, sid, key, digest)
	if err != nil {
		return 0, err
	}
	var inserted int64
	if n, err := res.RowsAffected(); err == nil && n == 1 {
		inserted, _ = res.LastInsertId()
	}
	var bound string
	if err := db.QueryRowContext(ctx, `SELECT name FROM input_attachments WHERE session_id=? AND message=? AND ordinal=-1`, sid, key).Scan(&bound); err != nil {
		return inserted, err
	}
	if bound != digest {
		return inserted, fmt.Errorf("file request key was reused with different files: %w", errCopy)
	}
	return inserted, nil
}

func (m *Manager) copyManifest(ctx context.Context, db ledger, files []control.IncomingFile) (string, int64, error) {
	if len(files) > CountLimit {
		return "", 0, errCopy
	}
	items := make([]manifestItem, len(files))
	total := 0
	for i, f := range files {
		if f.Copy == nil {
			return "", 0, errCopy
		}
		data, reason := m.copyData(ctx, db, f)
		total += len(data)
		if reason != "" || total > MessageLimit {
			return "", 0, errCopy
		}
		items[i] = manifestItem{f.Name, len(data), hash(data)}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "", 0, err
	}
	return hash(raw), int64(total), nil
}

// LocalFile contains bytes already authorized and bounded by a daemon provider.
type LocalFile struct {
	Name string
	Data []byte
}

// Prepare retains read-only snapshots in the originating session's ledger.
// All files are validated before storage. A snapshot counts against that
// session's storage cap. It stays while release has not been called, and
// while Referenced reports an input that still names it, such as a pending
// proposal after a restart; after that it may be reclaimed when the session
// needs room. Release is called once the call carrying refs has returned.
func (m *Manager) Prepare(ctx context.Context, sid int64, key string, files []LocalFile) (refs []control.IncomingFile, metadata []control.InputFile, release func(), err error) {
	if sid <= 0 || key == "" || len(files) > CountLimit {
		return nil, nil, nil, errCopy
	}
	reader := localReader{}
	refs = make([]control.IncomingFile, len(files))
	manifest := make([]manifestItem, len(files))
	var total int
	for i, f := range files {
		total += len(f.Data)
		if len(f.Data) > FileLimit || total > MessageLimit || !allowed(f.Data) || !matchesName(f.Name, f.Data) {
			return nil, nil, nil, fmt.Errorf("files must match their types and fit the attachment limits: %w", errCopy)
		}
		refs[i] = control.IncomingFile{Name: f.Name, URL: strconv.Itoa(i)}
		reader[refs[i].URL] = f.Data
		manifest[i] = manifestItem{f.Name, len(f.Data), hash(f.Data)}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, nil, nil, errCopy
	}
	digest := hash(raw)
	// Bind the caller's key before any partial preparation. Ordinal -1 is
	// metadata only and cannot be used as a copy capability. Identical file
	// sets share one immutable snapshot, reducing conservative retention.
	if _, err := bindManifest(ctx, m.Store.DB, sid, key, digest); err != nil {
		return nil, nil, nil, err
	}
	snapshotKey := snapshotPrefix + digest
	unpin := m.pin(sid, snapshotKey)
	defer func() {
		if err != nil {
			unpin()
		}
	}()
	// A start reserves recovery room for the same bytes again in this
	// session's budget (reserveRecovery): make room for both while it is
	// cheap. makeRoom adds what recovery already holds.
	if err := m.room(ctx, sid, 2*int64(total)); err != nil && !errors.Is(err, errNoRoom) {
		return nil, nil, nil, err
	}
	metadata, err = m.resolve(ctx, m.Store.DB, sid, snapshotKey, refs, reader, true, false, nil, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	for i := range refs {
		refs[i].URL = ""
		refs[i].Copy = &control.InputCopy{Session: sid, Message: snapshotKey, Ordinal: i}
		refs[i].Name = metadata[i].Name
	}
	return refs, metadata, unpin, nil
}

const snapshotPrefix = "scope-snapshot:"

type pin struct {
	session int64
	key     string
}

// pin keeps a snapshot from being reclaimed while the handoff that prepared
// it is still being made, before any durable input names it.
func (m *Manager) pin(sid int64, key string) func() {
	p := pin{sid, key}
	m.pinMu.Lock()
	if m.pins == nil {
		m.pins = make(map[pin]int)
	}
	m.pins[p]++
	m.pinMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.pinMu.Lock()
			defer m.pinMu.Unlock()
			if m.pins[p]--; m.pins[p] <= 0 {
				delete(m.pins, p)
			}
		})
	}
}

func (m *Manager) pinned(sid int64, key string) bool {
	m.pinMu.Lock()
	defer m.pinMu.Unlock()
	return m.pins[pin{sid, key}] > 0
}

// room makes room for size more bytes in session sid's storage, as a new
// copy would.
func (m *Manager) room(ctx context.Context, sid int64, size int64) error {
	v, _ := m.locks.LoadOrStore(sid, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	root, err := m.directory(sid)
	if err != nil {
		return err
	}
	defer root.Close()
	return m.makeRoom(ctx, root, sid, size)
}

// reclaimSnapshots removes the snapshots of session sid that no handoff in
// flight and no input still to be delivered names, oldest first, until size
// more bytes fit under limit. The receiving sessions hold their own copies.
// A snapshot's ledger rows go with its files, so the same files handed over
// again later are copied anew. A file that changed is kept, with its row.
func (m *Manager) reclaimSnapshots(ctx context.Context, r *os.Root, sid, size, limit int64) error {
	if m.Referenced == nil {
		return errNoRoom
	}
	rows, err := m.Store.DB.QueryContext(ctx, `SELECT message FROM input_attachments WHERE session_id=? AND ordinal>=0 AND path!='' AND substr(message,1,?)=? GROUP BY message ORDER BY min(id)`, sid, len(snapshotPrefix), snapshotPrefix)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if m.pinned(sid, key) {
			continue
		}
		referenced, err := m.Referenced(ctx, key)
		if err != nil {
			return err
		}
		if referenced {
			continue
		}
		if err := m.reclaimSnapshot(ctx, r, sid, key); err != nil {
			return err
		}
		n, err := used(r)
		if err != nil {
			return err
		}
		if n+size <= limit {
			return nil
		}
	}
	return errNoRoom
}

func (m *Manager) reclaimSnapshot(ctx context.Context, r *os.Root, sid int64, key string) error {
	rows, err := m.Store.DB.QueryContext(ctx, `SELECT id,path FROM input_attachments WHERE session_id=? AND message=? AND ordinal>=0 AND path!=''`, sid, key)
	if err != nil {
		return err
	}
	type copy struct {
		id   int64
		path string
	}
	var copies []copy
	for rows.Next() {
		var c copy
		if err = rows.Scan(&c.id, &c.path); err != nil {
			rows.Close()
			return err
		}
		copies = append(copies, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range copies {
		name := filepath.Base(c.path)
		if ok, err := m.unchanged(ctx, r, sid, name); err != nil || !ok {
			continue
		}
		if m.beforePrune != nil {
			m.beforePrune()
		}
		if err := m.prune(ctx, r, sid, name); err != nil {
			continue
		}
		if _, err := m.Store.DB.ExecContext(ctx, `DELETE FROM input_attachments WHERE id=?`, c.id); err != nil {
			return err
		}
	}
	return nil
}

type localReader map[string][]byte

func (r localReader) OpenAttachment(_ context.Context, key string) (io.ReadCloser, error) {
	b, ok := r[key]
	if !ok {
		return nil, errCopy
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *Manager) copyData(ctx context.Context, db ledger, ref control.IncomingFile) ([]byte, string) {
	c := ref.Copy
	var name, path, digest, identity, reason string
	var size int64
	if c == nil || c.Session <= 0 || c.Message == "" || c.Ordinal < 0 || c.Ordinal >= CountLimit {
		return nil, errCopy.Error()
	}
	err := db.QueryRowContext(ctx, `SELECT name,path,digest,identity,size,reason FROM input_attachments WHERE session_id=? AND message=? AND ordinal=?`, c.Session, c.Message, c.Ordinal).Scan(&name, &path, &digest, &identity, &size, &reason)
	if err != nil || reason != "" || path == "" || ref.Name != name || identity == "" || size < 0 || size > FileLimit {
		return nil, errCopy.Error()
	}
	root, err := m.directory(c.Session)
	if err != nil {
		return nil, errCopy.Error()
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errCopy.Error()
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != size || fileIdentity(st) != identity || st.Mode().Perm()&0222 != 0 {
		return nil, errCopy.Error()
	}
	b, err := io.ReadAll(io.LimitReader(f, FileLimit+1))
	if err != nil || int64(len(b)) != size || hash(b) != digest {
		return nil, errCopy.Error()
	}
	return b, ""
}
