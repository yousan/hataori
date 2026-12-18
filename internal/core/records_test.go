package core

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/host"
)

// stateRecords keeps sessions' records in the fixture's state tree, as the
// runner does.
type stateRecords struct{ root string }

func (s stateRecords) dir(id int64) string {
	return filepath.Join(s.root, "state", "sessions", strconv.FormatInt(id, 10))
}

func (s stateRecords) CompressRecords(_ context.Context, id int64) error {
	return host.CompressKept(s.dir(id))
}

func (s stateRecords) ExpandRecords(_ context.Context, id int64) error {
	return host.ExpandKept(s.dir(id))
}

// keptRestorer takes every workspace back from trash.
type keptRestorer struct{}

func (keptRestorer) Restore(context.Context, string, string, func(Placement) error) error { return nil }
func (keptRestorer) Trashed(control.ThreadID, string) (string, error)                     { return "", nil }
func (keptRestorer) Remake(context.Context, control.ThreadID, string, string, func(Placement) error) error {
	return nil
}

// fileID is what tells a file from another and from its earlier self.
type fileID struct {
	ino   uint64
	mtime int64
	data  string
}

// recordsOf returns the identity of every file in session sid's state
// directory, by name.
func (s stateRecords) recordsOf(t *testing.T, sid int64) map[string]fileID {
	t.Helper()
	es, err := os.ReadDir(s.dir(sid))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]fileID{}
	for _, e := range es {
		p := filepath.Join(s.dir(sid), e.Name())
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p)
		out[e.Name()] = fileID{uint64(st.Sys().(*syscall.Stat_t).Ino), st.ModTime().UnixNano(), string(b)}
	}
	return out
}

// write gives session sid records that name it.
func (s stateRecords) write(t *testing.T, sid int64) map[string][]byte {
	t.Helper()
	if err := os.MkdirAll(s.dir(sid), 0o700); err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{}
	for _, name := range host.KeptRecords {
		b := bytes.Repeat([]byte(name+" of session "+strconv.FormatInt(sid, 10)+"\n"), 100)
		if err := os.WriteFile(filepath.Join(s.dir(sid), name), b, 0o600); err != nil {
			t.Fatal(err)
		}
		want[name] = b
	}
	return want
}

// compressed checks that session sid holds its records only compressed,
// as want.
func (s stateRecords) compressed(t *testing.T, sid int64, want map[string][]byte) {
	t.Helper()
	for _, name := range host.KeptRecords {
		p := filepath.Join(s.dir(sid), name)
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("session %d still has %s: %v", sid, name, err)
		}
		if _, err := os.Lstat(p + host.CompressedSuffix); err != nil {
			t.Fatalf("session %d has no %s%s: %v", sid, name, host.CompressedSuffix, err)
		}
		if got, err := host.ReadKept(p); err != nil || !bytes.Equal(got, want[name]) {
			t.Fatalf("session %d's %s reads %q, %v", sid, name, got, err)
		}
	}
}

// Removing a thread compresses the records of each of its sessions, and
// changes no session of another thread: idle, running, asleep or closed.
// Removing it again, or the pass at start, leaves the compressed records
// as they are.
func TestRemoveCompressesTheThreadsRecords(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{})
	f.core.Remover = &fakeRemover{}
	recs := stateRecords{f.root}
	f.core.Records = recs
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: closer})

	removed, sid := f.idle(t, "removed")
	// An earlier session of the same thread.
	if _, err := f.core.Store.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,first_input) VALUES(0,?,'fake','closed',1,1,'')`, int64(removed)); err != nil {
		t.Fatal(err)
	}
	_, idle := f.idle(t, "idle")
	_, running := f.running(t, "running")
	_, asleep := f.asleep(t, "asleep")
	closed, closedSid := f.idle(t, "closed")
	if err := owner.CloseThread(ctx, closed); err != nil {
		t.Fatal(err)
	}
	want := map[int64]map[string][]byte{}
	for _, s := range []int64{0, sid, idle, running, asleep, closedSid} {
		want[s] = recs.write(t, s)
	}
	others := map[int64]map[string]fileID{}
	for _, s := range []int64{idle, running, asleep, closedSid} {
		others[s] = recs.recordsOf(t, s)
	}

	if err := owner.CloseThread(ctx, removed); err != nil {
		t.Fatal(err)
	}
	if err := owner.RemoveThread(ctx, removed); err != nil {
		t.Fatal(err)
	}
	for _, s := range []int64{0, sid} {
		recs.compressed(t, s, want[s])
	}
	before := map[int64]map[string]fileID{0: recs.recordsOf(t, 0), sid: recs.recordsOf(t, sid)}
	if n, err := f.core.CompressRemoved(ctx); err != nil || n != 1 {
		t.Fatalf("the pass at start: %d threads, %v", n, err)
	}
	for s, ids := range before {
		if got := recs.recordsOf(t, s); !sameFiles(got, ids) {
			t.Fatalf("compressed records of session %d changed: %v, were %v", s, got, ids)
		}
	}
	for s, ids := range others {
		if got := recs.recordsOf(t, s); !sameFiles(got, ids) {
			t.Fatalf("session %d of a thread not removed changed: %v, was %v", s, got, ids)
		}
	}
}

func sameFiles(a, b map[string]fileID) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// A crash after a removal wrote the .gz and before it removed the
// original, or before it began, leaves the thread removed with its records
// as they were: the pass at start compresses them, and nothing is lost.
func TestCompressRemovedFinishesWhatACrashLeft(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{})
	f.core.Remover = &fakeRemover{}
	recs := stateRecords{f.root}
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: closer})
	id, sid := f.idle(t, "k")
	want := recs.write(t, sid)
	// No Records: as a crash right after the thread was marked removed.
	if err := owner.CloseThread(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := owner.RemoveThread(ctx, id); err != nil {
		t.Fatal(err)
	}
	// And one .gz was renamed into place before the crash.
	p := filepath.Join(recs.dir(sid), host.EventsFile)
	if err := host.CompressKept(recs.dir(sid)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, want[host.EventsFile], 0o600); err != nil {
		t.Fatal(err)
	}

	f.core.Records = recs
	if n, err := f.core.CompressRemoved(ctx); err != nil || n != 1 {
		t.Fatalf("the pass at start: %d threads, %v", n, err)
	}
	recs.compressed(t, sid, want)
	if names := recs.recordsOf(t, sid); len(names) != len(host.KeptRecords) {
		t.Fatalf("the state directory holds %v", names)
	}
}

// Reopening a removed thread puts its records back as they were, for its
// host and the runner to append to.
func TestReopenExpandsARemovedThreadsRecords(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{})
	f.core.Remover = &fakeRemover{}
	f.core.Restorer = keptRestorer{}
	recs := stateRecords{f.root}
	f.core.Records = recs
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: reopener})
	id, sid := f.idle(t, "k")
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET agent_session_id = 'conv-k', spec = '{}'`); err != nil {
		t.Fatal(err)
	}
	want := recs.write(t, sid)
	if err := owner.CloseThread(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := owner.RemoveThread(ctx, id); err != nil {
		t.Fatal(err)
	}
	recs.compressed(t, sid, want)
	if _, err := owner.ReopenThread(ctx, id); err != nil {
		t.Fatal(err)
	}
	if st := f.threadState(t, id); st != control.Asleep {
		t.Fatalf("after the reopen the thread is %s", st)
	}
	got := recs.recordsOf(t, sid)
	if len(got) != len(host.KeptRecords) {
		t.Fatalf("after the reopen the state directory holds %v", got)
	}
	for _, name := range host.KeptRecords {
		if got[name].data != string(want[name]) {
			t.Fatalf("%s after the reopen: %q", name, got[name].data)
		}
	}
}
