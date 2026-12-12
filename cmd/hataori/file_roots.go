package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
)

// errFileOwner refuses a file_out whose session is not a stored session of
// its thread: neither policy can be chosen for it.
var errFileOwner = errors.New("the session is not one of the thread's")

// fileRoots is a chat front end's FileRoots for the instance at root.
// Which roots a thread's files may come from is decided from what is stored
// with the thread and its session, never from the event alone: a session
// that is not the thread's is refused, whatever the thread is.
//
// An ordinary thread's files come from its workspace and the session's
// state directory, as before. A confined thread's come only from its own
// directory, the scope's, and only when that directory is proved to share
// no directory with the instance's state tree, which holds every session's
// state and the attachments given to it (confinedFileRoots).
func fileRoots(st *store.Store, workspace func(context.Context, control.ThreadID) (string, error), root string) func(context.Context, control.ThreadID, int64) ([]string, error) {
	return func(ctx context.Context, id control.ThreadID, session int64) ([]string, error) {
		if st == nil {
			return nil, fmt.Errorf("file roots: session %d of thread %d: %w", session, id, errFileOwner)
		}
		var confined bool
		err := st.DB.QueryRowContext(ctx, `SELECT t.confined FROM sessions s JOIN threads t ON t.id = s.thread_id
			WHERE s.id = ? AND t.id = ?`, session, int64(id)).Scan(&confined)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("file roots: session %d of thread %d: %w", session, id, errFileOwner)
		}
		if err != nil {
			return nil, fmt.Errorf("file roots: session %d of thread %d: %w", session, id, err)
		}
		dir, err := workspace(ctx, id) // as stored with the thread
		if err != nil {
			return nil, err
		}
		if !confined {
			return []string{dir, runner.StateDir(root, session)}, nil
		}
		return confinedFileRoots(root, dir, session)
	}
}

// confinedFileRoots returns the directory a confined thread's files may be
// posted from: dir, the thread's own, spelled without symbolic links. The
// private trees it must not share a directory with are the instance's state
// tree and, inside it, the session's state directory and the attachments
// given to the session; chat.PlanConfinedFileRoots decides from their
// identities (dirIdentity), and any identity that cannot be proved refuses.
func confinedFileRoots(root, dir string, session int64) ([]string, error) {
	state := filepath.Join(root, "state")
	sessionsDir := filepath.Dir(runner.StateDir(root, 0))
	sessionDir := runner.StateDir(root, session)
	attachmentDir := filepath.Join(sessionDir, "attachments")

	publish, pubNames := dirIdentity(dir)
	var private chat.ConfinedPrivateFileRoots
	var privNames []string
	// The whole state tree holds every session's directory, so a private
	// directory that is not there yet is covered by its nearest existing
	// ancestor below it; the tree itself must be proved, and so must the
	// sessions directory, which a link can place outside it. No session's
	// directory or attachments may be a link: another session's state would
	// then lie outside every tree checked.
	stateID, names := dirIdentity(state)
	privNames = append(privNames, names...)
	private.State = append(private.State, stateID)
	held := stateID
	for _, d := range []string{sessionsDir, sessionDir, attachmentDir} {
		if _, err := os.Lstat(d); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return nil, chat.ErrConfinedFileRoots
		}
		id, names := dirIdentity(d)
		privNames = append(privNames, names...)
		if d != attachmentDir {
			private.State = append(private.State, id)
		}
		held = id
	}
	private.Attachments = []chat.FileRootIdentity{held}
	if !sessionsAreDirectories(sessionsDir) {
		return nil, chat.ErrConfinedFileRoots
	}

	// Identities are pathnames' devices and inodes, which a mount can show
	// twice: a private directory bind-mounted below the thread's directory
	// keeps the thread's lineage. The directory is proved only when the
	// mounts show no such alias.
	if publish.Observation == chat.FileRootVerified {
		mounts, err := listMounts()
		if err != nil || !mountsSeparate(mounts, pubNames, privNames) {
			publish.Observation = chat.FileRootUnknown
		}
	}

	ids, err := chat.PlanConfinedFileRoots([]chat.ConfinedFileRoot{{Identity: publish, Purpose: chat.ConfinedFileRootPublish}}, private)
	if err != nil {
		return nil, err
	}
	if len(ids) != 1 || ids[0] != publish.Lineage[len(publish.Lineage)-1] {
		return nil, chat.ErrConfinedFileRoots
	}
	return []string{pubNames[0]}, nil
}

// sessionsAreDirectories reports whether every session's directory under
// sessions, and its attachments, is a directory and not a link; a missing
// sessions directory holds none.
func sessionsAreDirectories(sessions string) bool {
	entries, err := os.ReadDir(sessions)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 {
			return false
		}
		if !e.IsDir() {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(sessions, e.Name(), "attachments")); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return false
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

// listMounts lists the mounts confinedFileRoots checks; a test replaces it.
var listMounts = fileMounts

// dirIdentity returns the identity of directory p for
// chat.PlanConfinedFileRoots and, when it is verified, p's spellings: first
// without symbolic links, then as the kernel names it if that differs. The
// directory is opened and the kernel names it (canonicalDir): one spelling
// for every alias, symbolic links and macOS firmlinks included. Its lineage
// is the device and inode of each directory on that spelling, from the
// namespace root down, each a directory and none a link. It is verified only
// when all of that holds and the last of them is the directory opened, which
// p still names; anything else leaves it unknown, which refuses.
func dirIdentity(p string) (chat.FileRootIdentity, []string) {
	var unknown chat.FileRootIdentity
	if !filepath.IsAbs(p) {
		return unknown, nil
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return unknown, nil
	}
	d, err := os.Open(real)
	if err != nil {
		return unknown, nil
	}
	defer d.Close()
	opened, err := d.Stat()
	if err != nil || !opened.IsDir() {
		return unknown, nil
	}
	openedID, ok := fileID(opened)
	if !ok {
		return unknown, nil
	}
	canonical, err := canonicalDir(d)
	if err != nil || !filepath.IsAbs(canonical) || filepath.Clean(canonical) != canonical {
		return unknown, nil
	}
	var prefixes []string
	for cur := canonical; ; cur = filepath.Dir(cur) {
		prefixes = append(prefixes, cur)
		if filepath.Dir(cur) == cur {
			break
		}
	}
	lineage := make([]string, 0, len(prefixes))
	for i := len(prefixes) - 1; i >= 0; i-- {
		fi, err := os.Lstat(prefixes[i])
		if err != nil || !fi.IsDir() {
			return unknown, nil
		}
		id, ok := fileID(fi)
		if !ok {
			return unknown, nil
		}
		lineage = append(lineage, id)
	}
	if lineage[len(lineage)-1] != openedID {
		return unknown, nil
	}
	// p must still name the directory opened.
	if fi, err := os.Stat(p); err != nil {
		return unknown, nil
	} else if id, ok := fileID(fi); !ok || id != openedID {
		return unknown, nil
	}
	names := []string{real}
	if canonical != real {
		names = append(names, canonical)
	}
	return chat.FileRootIdentity{Lineage: lineage, Observation: chat.FileRootVerified}, names
}
