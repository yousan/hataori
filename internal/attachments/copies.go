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
	"syscall"

	"github.com/yousan/hataori/internal/control"
)

var errCopy = errors.New("attachment copies could not be verified or stored; nothing was sent")

// LocalFile contains bytes already authorized and bounded by a daemon provider.
type LocalFile struct {
	Name string
	Data []byte
}

// Prepare retains read-only snapshots in the originating session's ledger.
// All files are validated before storage. Retained snapshots are not marked
// given or pruned: a pending proposal may still need them after a restart.
// They count against that session's existing storage cap.
func (m *Manager) Prepare(ctx context.Context, sid int64, key string, files []LocalFile) ([]control.IncomingFile, []control.InputFile, error) {
	if sid <= 0 || key == "" || len(files) > CountLimit {
		return nil, nil, errCopy
	}
	reader := localReader{}
	refs := make([]control.IncomingFile, len(files))
	type item struct {
		Name   string
		Size   int
		SHA256 string
	}
	manifest := make([]item, len(files))
	var total int
	for i, f := range files {
		total += len(f.Data)
		if len(f.Data) > FileLimit || total > MessageLimit || !allowed(f.Data) || !matchesName(f.Name, f.Data) {
			return nil, nil, fmt.Errorf("files must match their types and fit the attachment limits: %w", errCopy)
		}
		refs[i] = control.IncomingFile{Name: f.Name, URL: strconv.Itoa(i)}
		reader[refs[i].URL] = f.Data
		manifest[i] = item{f.Name, len(f.Data), hash(f.Data)}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, nil, errCopy
	}
	digest := hash(raw)
	// Bind the caller's key before any partial preparation. Ordinal -1 is
	// metadata only and cannot be used as a copy capability. Identical file
	// sets share one immutable snapshot, reducing conservative retention.
	_, err = m.Store.DB.ExecContext(ctx, `INSERT INTO input_attachments(session_id,message,ordinal,name) VALUES(?,?,-1,?) ON CONFLICT DO NOTHING`, sid, key, digest)
	if err != nil {
		return nil, nil, err
	}
	var bound string
	if err := m.Store.DB.QueryRowContext(ctx, `SELECT name FROM input_attachments WHERE session_id=? AND message=? AND ordinal=-1`, sid, key).Scan(&bound); err != nil {
		return nil, nil, err
	}
	if bound != digest {
		return nil, nil, fmt.Errorf("file request key was reused with different files: %w", errCopy)
	}
	snapshotKey := "scope-snapshot:" + digest
	metadata, err := m.resolve(ctx, m.Store.DB, sid, snapshotKey, refs, reader, true, false)
	if err != nil {
		return nil, nil, err
	}
	for i := range refs {
		refs[i].URL = ""
		refs[i].Copy = &control.InputCopy{Session: sid, Message: snapshotKey, Ordinal: i}
		refs[i].Name = metadata[i].Name
	}
	return refs, metadata, nil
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
