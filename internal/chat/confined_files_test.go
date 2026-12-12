package chat

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// confinedDirs makes a scope directory and a session state directory with
// its attachments, and gives the front end the roots a confined thread
// gets: the scope's directory only, unless ordinary is set, as before a
// thread's policy was checked.
func confinedDirs(t *testing.T, ordinary *atomic.Bool) (scope, state, attachments, copies string, opt func(*FrontEnd)) {
	base, err := filepath.EvalSymlinks(t.TempDir()) // as a confined thread's roots are spelled
	if err != nil {
		t.Fatal(err)
	}
	scope, state = filepath.Join(base, "scope"), filepath.Join(base, "state", "sessions", "1")
	attachments, copies = filepath.Join(state, "attachments"), filepath.Join(base, "copies")
	for _, d := range []string{scope, attachments} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return scope, state, attachments, copies, func(fe *FrontEnd) {
		fe.FileRoots = func(context.Context, control.ThreadID, int64) ([]string, error) {
			if ordinary != nil && ordinary.Load() {
				return []string{scope, state}, nil
			}
			return []string{scope}, nil
		}
		fe.ConfinedFiles = func(context.Context, control.ThreadID) (bool, error) {
			return ordinary == nil || !ordinary.Load(), nil
		}
		fe.FileDir = copies
	}
}

func writeMarker(t *testing.T, path, marker string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// copiesHolding returns the copies under dir whose bytes hold marker.
func copiesHolding(t *testing.T, dir, marker string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(marker)) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func postedBytes(t *testing.T, f *front, id control.ThreadID) string {
	t.Helper()
	var all strings.Builder
	for _, c := range fileCalls(f, id) {
		all.WriteString(c.Message.Text)
		for _, file := range c.Message.Files {
			b, _ := os.ReadFile(file.Path)
			all.Write(b)
		}
	}
	return all.String()
}

// A confined thread posts a file of its directory; a file of its session's
// state and an attachment given to it are refused, neither copied nor
// posted.
func TestConfinedThreadPostsOnlyItsOwnDirectory(t *testing.T) {
	scope, state, attachments, copies, opt := confinedDirs(t, nil)
	f := newFront(t, workspaces{}, opt)
	id, _ := f.started(t)
	f.showing(t)
	report := writeMarker(t, filepath.Join(scope, "report.txt"), "scope-bytes")
	private := writeMarker(t, filepath.Join(state, "state.json"), "state-marker")
	given := writeMarker(t, filepath.Join(attachments, "given.txt"), "attachment-marker")
	f.event(t, id, "file_out", map[string]any{"file": report, "more": []string{private, given}})
	f.event(t, id, "text", map[string]any{"text": "marker", "final": false})
	f.postedUntil(t, id, "marker")
	calls := fileCalls(f, id)
	if len(calls) != 4 || names(calls[0]) != "report.txt" {
		t.Fatalf("calls %+v", calls)
	}
	for _, c := range calls[1:3] {
		if len(c.Message.Files) != 0 || !strings.Contains(c.Message.Text, "only files in this thread's directory") {
			t.Fatalf("call %+v, want a refusal", c)
		}
	}
	posted := postedBytes(t, f, id)
	if !strings.Contains(posted, "scope-bytes") {
		t.Fatalf("the scope's file was not posted: %q", posted)
	}
	for _, m := range []string{"state-marker", "attachment-marker"} {
		if strings.Contains(posted, m) {
			t.Fatalf("posted %q", m)
		}
		if got := copiesHolding(t, copies, m); len(got) != 0 {
			t.Fatalf("copied %q to %v", m, got)
		}
	}
}

// A confined thread's root replaced by a link after it was given, here to
// the session's state, holds no file: the state is neither copied nor
// posted.
func TestConfinedRootReplacedByALinkHoldsNothing(t *testing.T) {
	scope, state, _, copies, opt := confinedDirs(t, nil)
	f := newFront(t, workspaces{}, opt)
	id, _ := f.started(t)
	f.showing(t)
	writeMarker(t, filepath.Join(state, "state.json"), "state-marker")
	if err := os.Remove(scope); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(state, scope); err != nil {
		t.Fatal(err)
	}
	f.event(t, id, "file_out", map[string]any{"file": filepath.Join(scope, "state.json")})
	f.event(t, id, "text", map[string]any{"text": "marker", "final": false})
	f.postedUntil(t, id, "marker")
	if c := fileCalls(f, id); len(c) != 2 || len(c[0].Message.Files) != 0 {
		t.Fatalf("calls %+v, want the file refused", c)
	}
	if strings.Contains(postedBytes(t, f, id), "state-marker") {
		t.Fatal("the session's state was posted")
	}
	if got := copiesHolding(t, copies, "state-marker"); len(got) != 0 {
		t.Fatalf("copied the session's state to %v", got)
	}
}

// A file_out event of a confined thread read again after its policy is
// checked does not post a copy taken before, under roots that held the
// session's state; the copy is left where it is. An event read again
// under the same policy still posts its first copy.
func TestConfinedEventReadAgainDoesNotPostAnOrdinaryCopy(t *testing.T) {
	var ordinary atomic.Bool
	ordinary.Store(true)
	scope, state, _, copies, opt := confinedDirs(t, &ordinary)
	f := newFront(t, workspaces{}, opt)
	id, _ := f.started(t)
	stop := f.showing(t)
	private := writeMarker(t, filepath.Join(state, "state.json"), "state-marker")
	f.event(t, id, "file_out", map[string]any{"file": private})
	waitFor(t, "the file under the old roots", func() bool { return len(fileCalls(f, id)) == 1 })
	old := copiesHolding(t, copies, "state-marker")
	if len(old) != 1 {
		t.Fatalf("copies %v, want the copy taken under the old roots", old)
	}
	stop()

	ordinary.Store(false)
	f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_cursors`)
	f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_outbox WHERE message LIKE '%state.json%'`) // as if it was never written
	stop = f.showing(t)
	f.event(t, id, "text", map[string]any{"text": "marker", "final": false})
	f.postedUntil(t, id, "marker")
	c := fileCalls(f, id)
	if len(c) != 3 || len(c[1].Message.Files) != 0 || !strings.Contains(c[1].Message.Text, "only files in this thread's directory") {
		t.Fatalf("calls %+v, want the file refused when read again", c)
	}
	if _, err := os.Stat(old[0]); err != nil {
		t.Fatalf("the old copy was not left in place: %v", err)
	}

	report := writeMarker(t, filepath.Join(scope, "report.txt"), "first")
	f.event(t, id, "file_out", map[string]any{"file": report})
	waitFor(t, "the scope's file", func() bool { return len(fileCalls(f, id)) == 4 })
	stop()
	writeMarker(t, report, "changed")
	f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_cursors`)
	f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_outbox WHERE message LIKE '%report.txt%'`)
	f.showing(t)
	f.event(t, id, "text", map[string]any{"text": "marker2", "final": false})
	f.postedUntil(t, id, "marker2")
	var last []byte
	for _, call := range fileCalls(f, id) {
		for _, file := range call.Message.Files {
			if file.Name == "report.txt" {
				last, _ = os.ReadFile(file.Path)
			}
		}
	}
	if string(last) != "first" {
		t.Fatalf("posted %q, want the confined thread's first copy", last)
	}
}

// When whether a thread is confined cannot be read, none of its files is
// posted, not even a copy kept from before.
func TestUnknownConfinementPostsNoFile(t *testing.T) {
	ws, _, _, opt := withDirs(t)
	var failing atomic.Bool
	f := newFront(t, workspaces{}, opt, func(fe *FrontEnd) {
		fe.ConfinedFiles = func(context.Context, control.ThreadID) (bool, error) {
			if failing.Load() {
				return false, os.ErrPermission
			}
			return false, nil
		}
	})
	id, _ := f.started(t)
	stop := f.showing(t)
	report := write(t, filepath.Join(ws, "report.txt"), 3)
	f.event(t, id, "file_out", map[string]any{"file": report})
	waitFor(t, "the file", func() bool { return len(fileCalls(f, id)) == 1 })
	stop()
	failing.Store(true)
	f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_cursors`)
	f.fe.Outbox.Store.DB.Exec(`DELETE FROM chat_outbox WHERE message LIKE '%report.txt%'`)
	f.showing(t)
	f.event(t, id, "text", map[string]any{"text": "marker", "final": false})
	f.postedUntil(t, id, "marker")
	c := fileCalls(f, id)
	if len(c) != 3 || len(c[1].Message.Files) != 0 || !strings.Contains(c[1].Message.Text, "cannot be checked") {
		t.Fatalf("calls %+v, want the file refused", c)
	}
}
