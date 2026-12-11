package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
)

// refusedSendFixture starts a worker without files and ends its turn. It
// returns the worker's thread, session and attachment directory.
func refusedSendFixture(t *testing.T) (*filesFixture, *core.Core, *fileWorker, control.ThreadID, int64, string) {
	t.Helper()
	f, c, w := workerFilesFixture(t)
	api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	id, err := api.Start(context.Background(), control.StartRequest{Key: "start", Scope: "c1", Repo: "https://example.com/r.git", Input: control.Input{Text: "plain"}})
	if err != nil || len(w.starts) != 1 {
		t.Fatalf("start: %d %v", id, err)
	}
	sid := w.starts[0].Session
	if err := c.Machine.Apply(context.Background(), sid, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.TurnEnded}}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.root, "state", "sessions", fmt.Sprint(sid), "attachments")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A file without a row is not the send's to remove.
	if err := os.WriteFile(filepath.Join(dir, "foreign"), []byte("not recorded"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes/a.md", "notes/b.md"} {
		put(t, f.dir, name, strings.Repeat("x\n", 1<<19)) // 1 MiB each
	}
	return f, c, w, id, sid, dir
}

type attachmentArea struct {
	Rows    []string
	Entries map[string]int64
}

func readAttachmentArea(t *testing.T, c *core.Core, sid int64, dir string) attachmentArea {
	t.Helper()
	var a attachmentArea
	rows, err := c.Store.DB.Query(`SELECT message,ordinal,given,path,reason FROM input_attachments WHERE session_id=? ORDER BY id`, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var message, path, reason string
		var ordinal, given int
		if err := rows.Scan(&message, &ordinal, &given, &path, &reason); err != nil {
			t.Fatal(err)
		}
		a.Rows = append(a.Rows, fmt.Sprintf("%s/%d given=%d path=%s reason=%s", message, ordinal, given, filepath.Base(path), reason))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.Entries = map[string]int64{}
	for _, e := range entries {
		st, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		a.Entries[e.Name()] = st.Size()
	}
	return a
}

// A send whose second scope file does not fit in the worker's storage is
// refused, names the limit, and leaves the worker's area as it was.
func TestWorkerSendRefusedForStorageLeavesNoCopies(t *testing.T) {
	f, c, w, id, sid, dir := refusedSendFixture(t)
	// Room for one of the two files: a sparse filler counts its full size.
	filler := filepath.Join(dir, "filler")
	if err := os.WriteFile(filler, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filler, attachments.SessionLimit-3<<19-int64(len("not recorded"))); err != nil {
		t.Fatal(err)
	}
	before := readAttachmentArea(t, c, sid, dir)
	api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	err := api.Send(context.Background(), id, "k1", control.Input{Text: "read these", ScopeFiles: []string{"notes/a.md", "notes/b.md"}}, control.Refuse)
	if err == nil || len(w.sends) != 0 {
		t.Fatalf("send: %v, delivered %d", err, len(w.sends))
	}
	if after := readAttachmentArea(t, c, sid, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused send changed the worker's attachments:\nbefore %+v\nafter  %+v", before, after)
	}
	if !strings.Contains(err.Error(), "storage limit") || strings.Contains(err.Error(), "verified") {
		t.Fatalf("the refusal does not name the storage limit: %v", err)
	}
}

// turnStarts starts the worker's turn once the copies resolved, so the send
// that would take them is refused as busy.
type turnStarts struct {
	*attachments.Manager
	m      *session.Machine
	copied *int
}

func (s turnStarts) ResolveSend(ctx context.Context, sid int64, client, message string, files []control.IncomingFile) ([]control.InputFile, func(bool), error) {
	out, done, err := s.Manager.ResolveSend(ctx, sid, client, message, files)
	if err == nil {
		*s.copied += len(out)
		err = s.m.Apply(ctx, sid, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.TurnStarted}})
	}
	return out, done, err
}

func TestWorkerSendRefusedAfterCopiesLeavesNoCopies(t *testing.T) {
	f, c, w, id, sid, dir := refusedSendFixture(t)
	var copied int
	c.Attachments = turnStarts{Manager: f.files.Copies, m: c.Machine, copied: &copied}
	before := readAttachmentArea(t, c, sid, dir)
	api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	err := api.Send(context.Background(), id, "k1", control.Input{Text: "read these", ScopeFiles: []string{"notes/a.md", "notes/b.md"}}, control.Refuse)
	if !errors.Is(err, core.ErrBusy) || len(w.sends) != 0 || copied != 2 {
		t.Fatalf("send: %v, copied %d, delivered %d", err, copied, len(w.sends))
	}
	if after := readAttachmentArea(t, c, sid, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused send left copies in the worker's attachments:\nbefore %+v\nafter  %+v", before, after)
	}
}
