package supervisor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// Keep each notice small; files beyond it stay untold for the next turn.
const memoryNoticeMax = 32
const memoryNoticeBytes = 4096

// A directory name cannot be a file-call acknowledgement. This private row
// distinguishes a complete empty baseline from a comparison not yet made.
const notesBaseline = "notes/"
const memorySkipped = "File changes were not compared: notes/ exceeds 2,000 files or the directory could not be inspected. File records are unchanged."

var errMemoryLimit = errors.New("too many notes to compare")

// memory reads only regular, addressable files, through no symbolic link.
// Large or unreadable files are compared by size and modification time.
func (s *Sessions) memory(ctx context.Context, dir string) (map[string]string, error) {
	f := &ScopeFiles{Store: s.Core.Store, Log: s.Log}
	root, err := f.open(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return memoryAt(ctx, f, root)
}

func memoryAt(ctx context.Context, f *ScopeFiles, root *os.Root) (map[string]string, error) {
	now := map[string]string{}
	buffer := make([]byte, 32<<10)
	for _, name := range UserFiles {
		hash, err := fingerprint(root, name, UserFileMax, buffer)
		if err != nil {
			return nil, err
		}
		now[name] = hash
	}
	st, err := root.Lstat("notes")
	if errors.Is(err, fs.ErrNotExist) {
		return now, nil
	}
	if err != nil {
		return nil, fault("looking at notes", err)
	}
	if !st.IsDir() { // a link or a non-directory is deliberately not followed
		return now, nil
	}
	notes, err := f.enter(root, "notes")
	if err != nil {
		return nil, err
	}
	defer notes.Close()
	count := 0
	var walk func(*os.Root, string, int) error
	walk = func(at *os.Root, prefix string, depth int) error {
		es, err := entries(at)
		if err != nil {
			return err
		}
		for _, e := range es {
			if err := ctx.Err(); err != nil {
				return err
			}
			if pathPart(e.Name()) != nil {
				continue
			}
			if e.IsDir() {
				if depth >= pathParts {
					continue
				}
				sub, err := f.enter(at, e.Name())
				if err != nil {
					return err // not a complete snapshot; retain every old record
				}
				err = walk(sub, prefix+e.Name()+"/", depth+1)
				sub.Close()
				if err != nil {
					return err
				}
				continue
			}
			st, err := at.Lstat(e.Name())
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return fault("looking at a note", err)
			}
			if !st.Mode().IsRegular() {
				continue
			}
			count++
			if count > listMax {
				return errMemoryLimit
			}
			hash, err := fingerprint(at, e.Name(), FileMax, buffer)
			if err != nil {
				return err
			}
			now[prefix+e.Name()] = hash
		}
		return nil
	}
	if err := walk(notes, "notes/", 2); err != nil {
		return nil, err
	}
	return now, nil
}

func fingerprint(at *os.Root, name string, limit int, buffer []byte) (string, error) {
	st, err := at.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fault("looking at a file fingerprint", err)
	}
	if !st.Mode().IsRegular() {
		return "", nil
	}
	stamp := fmt.Sprintf("stat:%d:%d", st.Size(), st.ModTime().UnixNano())
	if st.Size() <= int64(limit) {
		fh, err := at.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return stamp, nil
			}
			return "", fault("opening a file fingerprint", err)
		}
		defer fh.Close()
		opened, err := fh.Stat()
		if err != nil || !os.SameFile(st, opened) || !opened.Mode().IsRegular() {
			return "", refusal("the fingerprint file was replaced while it was read")
		}
		// Hash raw bytes, matching instruction-layer hashes, without allocating
		// the text and file-API response for every note in the tree.
		hash := sha256.New()
		n, err := io.CopyBuffer(hash, io.LimitReader(fh, int64(limit)+1), buffer)
		if err != nil {
			return "", fault("reading a file fingerprint", err)
		}
		if err == nil && n <= int64(limit) {
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
	}
	return stamp, nil
}

// Baseline only unknown notes. An earlier file read/write remains an actual
// acknowledgement, and an empty tree is still a complete baseline. Upgraded
// sessions cannot reconstruct note history, so start tracking notes now.
func baselineNotes(ctx context.Context, tx *store.Tx, sid int64, told, now map[string]string) error {
	if _, ok := told[notesBaseline]; ok {
		return nil
	}
	for name, hash := range now {
		if !strings.HasPrefix(name, "notes/") {
			continue
		}
		if _, known := told[name]; known {
			continue
		}
		if err := remember(ctx, tx, sid, name, hash); err != nil {
			return err
		}
		told[name] = hash
	}
	if err := remember(ctx, tx, sid, notesBaseline, "baseline"); err != nil {
		return err
	}
	told[notesBaseline] = "baseline"
	return nil
}

func fileChangesText(changes []Change) string {
	var names []string
	for _, c := range changes {
		if c.Uncompared {
			return memorySkipped
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return ""
	}
	return FilesChanged(names)
}

func recordedSession(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, sid int64) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name, told FROM supervisor_session_files WHERE session_id = ?`, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var name, hash string
		if err := rows.Scan(&name, &hash); err != nil {
			return nil, err
		}
		m[name] = hash
	}
	return m, rows.Err()
}

func remember(ctx context.Context, tx *store.Tx, sid int64, name, hash string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO supervisor_session_files (session_id, name, told) VALUES (?, ?, ?)
 ON CONFLICT (session_id, name) DO UPDATE SET told = excluded.told`, sid, name, hash)
	return err
}

func sessionID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, thread control.ThreadID) (int64, error) {
	var sid int64
	err := q.QueryRowContext(ctx, `SELECT id FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1`, int64(thread)).Scan(&sid)
	return sid, err
}

func memoryChanges(sid int64, told, now map[string]string) []Change {
	names := make([]string, 0, len(told)+len(now))
	for name := range told {
		names = append(names, name)
	}
	for name := range now {
		if _, ok := told[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var changes []Change
	bytes := 0
	for _, name := range names {
		if name == notesBaseline {
			continue
		}
		if told[name] == now[name] {
			continue
		}
		if len(changes) >= memoryNoticeMax || bytes+len(name) > memoryNoticeBytes {
			break
		}
		changes = append(changes, Change{Name: name, Was: told[name], Now: now[name], Session: sid})
		bytes += len(name)
	}
	return changes
}

// TurnContext is the daemon's context for a conversation's next input.
// The core persists it with the pending input, outside the input event.
func (s *Sessions) TurnContext(ctx context.Context, tx *store.Tx, sid int64) (string, error) {
	var kind control.ThreadKind
	var dir string
	var launched bool
	if err := tx.QueryRowContext(ctx, `SELECT t.kind, t.workspace, s.spec != '' FROM threads t JOIN sessions s ON s.thread_id = t.id WHERE s.id = ?`, sid).Scan(&kind, &dir, &launched); err != nil {
		return "", err
	}
	if kind != control.KindConversation {
		return "", nil
	}
	now, err := s.memory(ctx, dir)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return memorySkipped + "\n\n", nil
	}
	told, err := recordedSession(ctx, tx, sid)
	if err != nil {
		return "", err
	}
	if err := baselineNotes(ctx, tx, sid, told, now); err != nil {
		return "", err
	}
	// At a session's first launch its user files are supplied as instructions;
	// its notes already have a baseline. An upgraded live conversation still
	// needs a notice for its current user files, absent historical records.
	if !launched {
		for _, name := range UserFiles {
			delete(now, name)
			delete(told, name)
		}
	}
	changes := memoryChanges(sid, told, now)
	var names []string
	for _, c := range changes {
		if err := remember(ctx, tx, sid, c.Name, c.Now); err != nil {
			return "", err
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return "", nil
	}
	return FilesChanged(names) + "\n\n", nil
}

// acknowledge remembers exactly the content given by a file call. The
// caller holds the scope's write lock when acknowledging a successful write.
func (s *ScopeFiles) acknowledge(ctx context.Context, thread control.ThreadID, sid int64, path, version string) error {
	if sid == 0 {
		return nil
	}
	if !slices.Contains(UserFiles, path) && !strings.HasPrefix(path, "notes/") {
		return nil
	}
	return s.Store.Update(ctx, func(tx *store.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND thread_id=?)`, sid, int64(thread)).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		return remember(ctx, tx, sid, path, version)
	})
}

// acknowledgeFile records the response, rather than scanning after another
// session could have overwritten it. Metadata fallback is captured under
// the same directory lock as the file call.
func (s *ScopeFiles) acknowledgeFile(ctx context.Context, thread control.ThreadID, sid int64, root *os.Root, path, version string, size int64) error {
	name := path
	limit := FileMax
	if user := userFile(root, path); user != "" {
		name, limit = user, UserFileMax
	}
	if size > int64(limit) {
		st, err := root.Lstat(path)
		if err != nil {
			return err
		}
		version = fmt.Sprintf("stat:%d:%d", st.Size(), st.ModTime().UnixNano())
	}
	return s.acknowledge(ctx, thread, sid, name, version)
}
