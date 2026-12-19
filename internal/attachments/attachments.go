// Package attachments keeps bounded copies of authorized chat input outside
// workspaces. Its ledger records ownership and delivery before any pruning.
package attachments

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

const (
	FileLimit    = 8 * 1024 * 1024
	MessageLimit = 20 * 1024 * 1024
	SessionLimit = 100 * 1024 * 1024
	CountLimit   = 10
)

type Manager struct {
	Root   string
	Store  *store.Store
	Driver func(string) surface.Driver
	// Referenced reports whether an input not yet delivered (a pending
	// proposal, a held or first input) still names the prepared snapshot
	// ledger key. A snapshot is reclaimed only when it reports false. Nil
	// keeps every snapshot.
	Referenced       func(ctx context.Context, key string) (bool, error)
	locks            sync.Map
	pinMu            sync.Mutex
	pins             map[pin]int // snapshots of handoffs still in flight
	claimsMu         sync.Mutex
	claims           map[claimKey]*sendClaim
	recoveryMu       sync.Mutex
	recoveryReserved map[int64]int64
	// sessionLimit is overridden only by storage-pruning tests.
	sessionLimit int64
	beforePrune  func() // tests: a file changes after the eligibility check
	beforeRemove func() // tests: the original name is replaced after isolation
}

func (m *Manager) Resolve(ctx context.Context, sid int64, client, message string, files []control.IncomingFile) ([]control.InputFile, error) {
	strict := false
	for _, f := range files {
		strict = strict || f.Copy != nil
	}
	var reader surface.AttachmentReader
	if m.Driver != nil {
		reader, _ = m.Driver(client).(surface.AttachmentReader)
	}
	return m.resolve(ctx, m.Store.DB, sid, message, files, reader, strict, false, nil, nil)
}

// ResolveSend resolves the files of an input to a running session, as
// Resolve does, and returns done, which the caller must call once with
// whether the input was taken. For required copies, when no caller that
// resolved the same message took it, done removes the rows and copies those
// resolutions added, so a refused send leaves the session's attachment area
// as it found it. Chat attachments are kept: a refused chat message is tried
// again under its key and reuses them instead of fetching them again.
func (m *Manager) ResolveSend(ctx context.Context, sid int64, client, message string, files []control.IncomingFile) ([]control.InputFile, func(bool), error) {
	strict := false
	for _, f := range files {
		strict = strict || f.Copy != nil
	}
	if !strict {
		out, err := m.Resolve(ctx, sid, client, message, files)
		return out, func(bool) {}, err
	}
	var reader surface.AttachmentReader
	if m.Driver != nil {
		reader, _ = m.Driver(client).(surface.AttachmentReader)
	}
	done := func(bool) {}
	out, err := m.resolve(ctx, m.Store.DB, sid, message, files, reader, true, false, nil, &done)
	return out, done, err
}

type ledger interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// ResolveTx prepares required copies for a newly inserted session, before its
// creation commits. It neither prunes nor uses a second database connection.
// No other operation can know this uncommitted session, so no session lock is
// taken while holding the store's single-connection transaction.
func (m *Manager) ResolveTx(ctx context.Context, tx *store.Tx, sid int64, message string, files []control.IncomingFile) ([]control.InputFile, func(bool), error) {
	created := &rollbackCopies{}
	created.manager = m
	for _, file := range files {
		if file.Copy == nil || file.Copy.Session <= 0 || (created.origin != 0 && created.origin != file.Copy.Session) {
			return nil, created.done, errCopy
		}
		created.origin = file.Copy.Session
	}
	out, err := m.resolve(ctx, tx, sid, message, files, nil, true, true, created, nil)
	return out, created.done, err
}

// resolve copies files for one message of session sid. Outside a transaction
// a failure removes the rows and copies this call added; with claim set, a
// success registers them under the message and sets *claim to its release.
func (m *Manager) resolve(ctx context.Context, db ledger, sid int64, message string, files []control.IncomingFile, reader surface.AttachmentReader, strict, transactional bool, created *rollbackCopies, claim *func(bool)) (out []control.InputFile, err error) {
	if message == "" {
		if strict {
			return nil, errCopy
		}
		return skipped(files, "attachment message identity is missing", control.SkipIdentityMissing), nil
	}
	if !transactional {
		mu := m.sessionLock(sid)
		mu.Lock()
		defer mu.Unlock()
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	root, err := m.directory(sid)
	if err != nil {
		if strict {
			return nil, errCopy
		}
		return skipped(files, "attachment storage is unavailable", control.SkipStorageUnavailable), nil
	}
	defer root.Close()
	var own added
	if !transactional {
		// Runs before root closes and the session lock is released, so no
		// other resolution can have reused what this call added.
		defer func() {
			if err != nil {
				m.discard(root, sid, message, own)
			} else if claim != nil {
				*claim = m.claim(sid, message, own)
			}
		}()
	}
	if created != nil {
		created.root, err = root.OpenRoot(".")
		if err != nil {
			return nil, errCopy
		}
	}
	// Bind the target's request too: a failed send may already have saved
	// some copies, and another originating session can reuse its key.
	for _, f := range files {
		if f.Copy != nil {
			digest, projected, err := m.copyManifest(ctx, db, files)
			if err != nil {
				return nil, err
			}
			if transactional {
				created.release, err = m.reserveRecovery(created.origin, projected)
				if errors.Is(err, errNoRoom) {
					return nil, &FullError{Origin: true}
				}
				if err != nil {
					return nil, err
				}
			}
			own.manifest, err = bindManifest(ctx, db, sid, message, digest)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	var total int64
	for i, f := range files {
		result := control.InputFile{Name: f.Name}
		var size int64
		err := db.QueryRowContext(ctx, `SELECT name, path, reason, reason_code, size FROM input_attachments WHERE session_id=? AND message=? AND ordinal=?`, sid, message, i).Scan(&result.Name, &result.Path, &result.Reason, &result.ReasonCode, &size)
		if err == nil {
			total += size
			if result.Path != "" {
				if ok, _ := m.unchangedLedger(ctx, db, root, sid, filepath.Base(result.Path)); !ok {
					result.Path = ""
					result.Reason, result.ReasonCode = "the saved copy changed or is unavailable", control.SkipCopyChanged
				}
			}
			if strict || f.Copy != nil {
				if result.Reason != "" || result.Path == "" {
					return nil, errCopy
				}
				st, statErr := root.Lstat(filepath.Base(result.Path))
				if statErr != nil || st.Mode().Perm()&0222 != 0 {
					return nil, errCopy
				}
				var digest string
				if err := db.QueryRowContext(ctx, `SELECT digest FROM input_attachments WHERE session_id=? AND message=? AND ordinal=?`, sid, message, i).Scan(&digest); err != nil {
					return nil, err
				}
				result.Size, result.SHA256 = size, digest
				if f.Copy != nil {
					data, reason := m.copyData(ctx, db, f)
					if reason != "" || result.Name != f.Name || size != int64(len(data)) || digest != hash(data) {
						return nil, errCopy
					}
				}
			}
			out = append(out, result)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		var data []byte
		switch {
		case i >= CountLimit:
			result.Reason, result.ReasonCode = "too many files (limit 10)", control.SkipCountLimit
		case f.Copy != nil:
			data, result.Reason = m.copyData(ctx, db, f)
			size = int64(len(data))
			total += size
		case reader == nil:
			result.Reason, result.ReasonCode = "the chat service cannot fetch attachments", control.SkipCannotFetch
		case total >= MessageLimit:
			result.Reason, result.ReasonCode = "message byte limit (20 MB)", control.SkipMessageLimit
		default:
			data, result.Reason, result.ReasonCode = read(fetchCtx, reader, f.URL, MessageLimit-total)
			size = int64(len(data))
			total += size
			if result.Reason == "" && !matchesName(f.Name, data) {
				result.Reason, result.ReasonCode = "file type does not match its name", control.SkipTypeMismatch
			}
			if result.Reason == "" && total > MessageLimit {
				result.Reason, result.ReasonCode = "message byte limit (20 MB)", control.SkipMessageLimit
			}
		}
		if (strict || f.Copy != nil) && (result.Reason != "" || total > MessageLimit) {
			return nil, errCopy
		}
		var digest, identity string
		var releaseRoom func()
		noRoom := false
		if result.Reason == "" {
			size = int64(len(data))
			room := func() error {
				if !transactional {
					if err := m.makeRoom(ctx, root, sid, size); err != nil {
						return err
					}
					var err error
					releaseRoom, err = m.reserveRecovery(sid, size)
					return err
				}
				n, err := used(root)
				if err != nil {
					return err
				}
				if n+size > m.limit() {
					return errNoRoom
				}
				return nil
			}
			if err := room(); err != nil {
				result.Reason, result.ReasonCode = "attachment storage cannot be measured or prepared", control.SkipStoragePrepare
				if errors.Is(err, errNoRoom) {
					result.Reason, result.ReasonCode = "session storage limit (100 MB), no safe copy to remove", control.SkipSessionLimit
					noRoom = true
				}
			} else {
				name := filename(message, i, f.Name)
				// O_EXCL refuses symlinks, hard links and existing names alike.
				dst, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
				if errors.Is(err, os.ErrExist) {
					// A crash may have left an unrecorded copy. It is not ours to
					// overwrite or remove: make a different new file on recovery.
					var nonce [16]byte
					if _, err = rand.Read(nonce[:]); err == nil {
						name += "-" + hex.EncodeToString(nonce[:])
						dst, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
					}
				}
				if err != nil {
					result.Reason, result.ReasonCode = "a new attachment file could not be created", control.SkipCreateFailed
				} else {
					if created != nil {
						st, statErr := dst.Stat()
						if statErr != nil {
							dst.Close()
							return nil, errCopy
						}
						created.files = append(created.files, rollbackCopy{name: name, identity: fileIdentity(st)})
					}
					_, err = dst.Write(data)
					if err == nil && (strict || f.Copy != nil) {
						err = dst.Chmod(0400)
					}
					if err == nil {
						err = dst.Sync()
					}
					st, statErr := dst.Stat()
					closeErr := dst.Close()
					if err != nil || statErr != nil || closeErr != nil {
						result.Reason, result.ReasonCode = "the attachment copy could not be saved", control.SkipSaveFailed
					} else {
						digest = hash(data)
						identity = fileIdentity(st)
						result.Path = filepath.Join(m.Root, "state", "sessions", strconv.FormatInt(sid, 10), "attachments", name)
					}
				}
			}
		}
		if releaseRoom != nil {
			releaseRoom()
		}
		if strict || f.Copy != nil {
			if noRoom {
				// Prepare reads local files into the sending session's
				// snapshot; copy references go into the receiving session.
				_, origin := reader.(localReader)
				return nil, &FullError{Origin: origin}
			}
			if result.Reason != "" || result.Path == "" {
				return nil, errCopy
			}
			result.Size, result.SHA256 = size, digest
		}
		// Never delete an unrecorded or half-written file: there is no durable
		// ownership proof for it. Directory accounting still counts its bytes.
		res, err := db.ExecContext(ctx, `INSERT INTO input_attachments (session_id,message,ordinal,name,path,digest,identity,size,reason,reason_code) VALUES (?,?,?,?,?,?,?,?,?,?)`, sid, message, i, result.Name, result.Path, digest, identity, size, result.Reason, result.ReasonCode)
		if err != nil {
			return nil, err
		}
		if !transactional {
			id, err := res.LastInsertId()
			if err != nil {
				return nil, err
			}
			own.rows = append(own.rows, addedRow{id: id, path: result.Path})
		}
		out = append(out, result)
	}
	return out, nil
}

func skipped(files []control.IncomingFile, reason, code string) []control.InputFile {
	out := make([]control.InputFile, len(files))
	for i, f := range files {
		out[i] = control.InputFile{Name: f.Name, Reason: reason, ReasonCode: code}
	}
	return out
}

// read fetches one attachment. A skipped file gets its reason and that
// reason's code, both chosen at the branch.
func read(ctx context.Context, r surface.AttachmentReader, address string, remaining int64) ([]byte, string, string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	src, err := r.OpenAttachment(ctx, address)
	if err != nil {
		return nil, "not fetched", control.SkipNotFetched
	}
	defer src.Close()
	limit := int64(FileLimit + 1)
	if remaining+1 < limit {
		limit = remaining + 1
	}
	data, err := io.ReadAll(io.LimitReader(src, limit))
	if err != nil {
		return data, "not fetched", control.SkipNotFetched
	}
	if int64(len(data)) > remaining {
		return data, "message byte limit (20 MB)", control.SkipMessageLimit
	}
	if len(data) > FileLimit {
		return data, "file byte limit (8 MB)", control.SkipFileLimit
	}
	if !allowed(data) {
		return data, "unsupported file type", control.SkipUnsupportedType
	}
	return data, "", ""
}

func allowed(b []byte) bool {
	// Binary signatures take precedence over extensions and reported MIME.
	t := http.DetectContentType(b)
	if strings.HasPrefix(t, "image/png") || strings.HasPrefix(t, "image/jpeg") || strings.HasPrefix(t, "image/gif") || strings.HasPrefix(t, "image/webp") || bytes.HasPrefix(b, []byte("%PDF-")) {
		return true
	}
	// Avoid accepting archives whose headers happen to be valid UTF-8 (tar,
	// zip with empty entries, gzip, 7z, RAR); never expand anything.
	if strings.Contains(t, "zip") || strings.Contains(t, "rar") || strings.Contains(t, "gzip") ||
		bytes.HasPrefix(b, []byte{'P', 'K', 3, 4}) || bytes.HasPrefix(b, []byte{'P', 'K', 5, 6}) || bytes.HasPrefix(b, []byte{'P', 'K', 7, 8}) ||
		bytes.HasPrefix(b, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}) || bytes.HasPrefix(b, []byte("Rar!")) ||
		(len(b) > 262 && string(b[257:262]) == "ustar") {
		return false
	}
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c < 32 && c != '\n' && c != '\r' && c != '\t' {
			return false
		}
	}
	return true
}

func hash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func fileIdentity(st os.FileInfo) string {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", s.Dev, s.Ino)
	}
	return ""
}
func safe(s string, n int) string {
	var b strings.Builder
	for _, c := range s {
		if b.Len() >= n {
			break
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			b.WriteByte(byte(c))
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), ".")
}
func filename(message string, i int, name string) string {
	return "m" + safe(message, 48) + "-" + hash([]byte(message))[:12] + "-" + strconv.Itoa(i) + "-" + safe(name, 100)
}

// directory opens every component without following a link. os.Root also
// contains races where a component is replaced while it is being opened.
func (m *Manager) directory(sid int64) (*os.Root, error) {
	return m.openDirectories([]string{"state", "sessions", strconv.FormatInt(sid, 10), "attachments"})
}

func (m *Manager) openDirectories(parts []string) (*os.Root, error) {
	r, err := os.OpenRoot(m.Root)
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		if err = r.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			r.Close()
			return nil, err
		}
		st, e := r.Lstat(p)
		if e != nil || !st.IsDir() {
			r.Close()
			return nil, fmt.Errorf("attachment directory is not a directory")
		}
		sub, e := r.OpenRoot(p)
		if e != nil {
			r.Close()
			return nil, e
		}
		at, e := sub.Stat(".")
		if e != nil || !os.SameFile(st, at) {
			sub.Close()
			r.Close()
			return nil, fmt.Errorf("attachment directory changed")
		}
		r.Close()
		r = sub
	}
	return r, nil
}

func (m *Manager) unchanged(ctx context.Context, r *os.Root, sid int64, name string) (bool, error) {
	return m.unchangedLedger(ctx, m.Store.DB, r, sid, name)
}

func (m *Manager) unchangedLedger(ctx context.Context, db ledger, r *os.Root, sid int64, name string) (bool, error) {
	var digest, identity string
	err := db.QueryRowContext(ctx, `SELECT digest,identity FROM input_attachments WHERE session_id=? AND path=?`, sid, filepath.Join(m.Root, "state", "sessions", strconv.FormatInt(sid, 10), "attachments", name)).Scan(&digest, &identity)
	if err != nil {
		return false, err
	}
	st, err := r.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || identity == "" || fileIdentity(st) != identity || st.Size() > FileLimit {
		return false, err
	}
	f, err := r.Open(name)
	if err != nil {
		return false, err
	}
	defer f.Close()
	at, err := f.Stat()
	if err != nil || !os.SameFile(st, at) {
		return false, err
	}
	b, err := io.ReadAll(io.LimitReader(f, FileLimit+1))
	if err != nil {
		return false, err
	}
	end, err := r.Lstat(name)
	return err == nil && os.SameFile(at, end) && hash(b) == digest, nil
}

func used(r *os.Root) (int64, error) {
	d, err := r.Open(".")
	if err != nil {
		return 0, err
	}
	defer d.Close()
	entries, err := d.ReadDir(10001)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	if len(entries) > 10000 {
		return 0, errCopy
	}
	var total int64
	for _, entry := range entries {
		st, err := r.Lstat(entry.Name())
		if err != nil {
			return 0, err
		}
		if st.Mode().IsRegular() {
			if st.Size() < 0 || st.Size() > math.MaxInt64-total {
				return 0, errCopy
			}
			total += st.Size()
		}
	}
	return total, nil
}
func (m *Manager) limit() int64 {
	if m.sessionLimit > 0 {
		return m.sessionLimit
	}
	return SessionLimit
}

func (m *Manager) makeRoom(ctx context.Context, r *os.Root, sid int64, size int64) error {
	limit := m.limit()
	// Recovery copies and the reservations of starts still being made share
	// this budget (reserveRecovery), so make room for them too. A recovery
	// that cannot be measured is left to that reservation to refuse.
	held, err := m.recoveryHeld(sid)
	if err != nil {
		held = 0
	}
	if held > limit-size {
		// Removing every copy here would still not be enough.
		return errNoRoom
	}
	size += held
	n, err := used(r)
	if err != nil {
		return err
	}
	if n+size <= limit {
		return nil
	}
	rows, err := m.Store.DB.QueryContext(ctx, `SELECT id,path FROM input_attachments WHERE session_id=? AND given=1 AND path!='' ORDER BY id`, sid)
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
		ok, err := m.unchanged(ctx, r, sid, name)
		if err != nil || !ok {
			continue
		}
		if m.beforePrune != nil {
			m.beforePrune()
		}
		if err = m.prune(ctx, r, sid, name); err != nil {
			continue
		}
		if _, err = m.Store.DB.ExecContext(ctx, `UPDATE input_attachments SET path='',reason='copy expired at session storage limit',reason_code=? WHERE id=?`, control.SkipCopyExpired, c.id); err != nil {
			return err
		}
		n, err = used(r)
		if err != nil {
			return err
		}
		if n+size <= limit {
			return nil
		}
	}
	return m.reclaimSnapshots(ctx, r, sid, size, limit)
}

var errNoRoom = errors.New("no safe attachment copy to remove")

// GivenTx records only files whose input the adapter confirmed as delivered.
// Merely accepting an input, writing it, or failing delivery is not enough.
// A replacement may confirm an inherited copy from an older session of its
// own thread. Ownership and the original copy path stay with that session.
func GivenTx(ctx context.Context, tx *store.Tx, sid int64, files []control.InputFile) error {
	for _, f := range files {
		if f.Path != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE input_attachments SET given=1 WHERE path=? AND session_id IN (
				SELECT source.id FROM sessions source JOIN sessions target ON source.thread_id=target.thread_id
				WHERE target.id=? AND source.id<=target.id)`, f.Path, sid); err != nil {
				return err
			}
		}
	}
	return nil
}

func matchesName(name string, b []byte) bool {
	want := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".pdf": "application/pdf"}[strings.ToLower(filepath.Ext(name))]
	return want == "" || http.DetectContentType(b) == want
}

// prune moves the entry into a fresh private directory before verifying it
// again. An entry replaced at the old name is never unlinked after a stale
// check. Anything uncertain is kept, with an exclusive link back when the
// original name is still free; it is never restored over another file.
func (m *Manager) prune(ctx context.Context, r *os.Root, sid int64, name string) error {
	parent, err := m.openDirectories([]string{"state", "sessions", strconv.FormatInt(sid, 10)})
	if err != nil {
		return err
	}
	defer parent.Close()
	at, err := parent.Lstat("attachments")
	if err != nil {
		return err
	}
	opened, err := r.Stat(".")
	if err != nil || !os.SameFile(at, opened) {
		return fmt.Errorf("attachment directory changed")
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	dir := ".attachment-gc-" + hex.EncodeToString(nonce[:])
	if err = parent.Mkdir(dir, 0700); err != nil {
		return err
	}
	isolated, err := parent.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer isolated.Close()
	if err = parent.Rename("attachments/"+name, dir+"/"+name); err != nil {
		parent.Remove(dir)
		return err
	}
	ok, err := m.unchanged(ctx, isolated, sid, name)
	if err != nil || !ok {
		// Keep the isolated link even when the public name could be restored:
		// an open descriptor may still be writing the preserved file.
		parent.Link(dir+"/"+name, "attachments/"+name)
		return fmt.Errorf("changed attachment preserved in %s", dir)
	}
	if m.beforeRemove != nil {
		m.beforeRemove()
	}
	if err = isolated.Remove(name); err != nil {
		return err
	}
	parent.Remove(dir) // only our now-empty directory; refuses another entry
	return nil
}
