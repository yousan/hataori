package supervisor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

type fileWorker struct {
	core.Runner
	m      *session.Machine
	starts []core.Launch
	sends  []control.Input
}

func (w *fileWorker) Start(ctx context.Context, l core.Launch) error {
	w.starts = append(w.starts, l)
	if err := w.m.Apply(ctx, l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
		return err
	}
	return w.m.Apply(ctx, l.Session, session.Input{Kind: session.Send, Key: l.Key, Principal: l.Principal, Text: l.Input.Text, Files: l.Input.Files})
}
func (w *fileWorker) Deliver(_ context.Context, _, _ int64, in control.Input) error {
	w.sends = append(w.sends, in)
	return nil
}
func (*fileWorker) Device(context.Context, int64) string { return "" }
func (*fileWorker) OnPipes(int64) bool                   { return true }

type fileOwner struct{ n int }

func (o *fileOwner) NewThread(_ context.Context, scope, _, _ string) (control.LinkRef, bool, error) {
	o.n++
	return control.LinkRef{Client: "chat", Channel: scope, Thread: fmt.Sprint(o.n)}, true, nil
}

type fileWorkspace struct {
	core.Workspaces
	dir string
}

func (w fileWorkspace) Make(context.Context, control.ThreadID, string, func(core.Placement) error) (string, error) {
	return w.dir, nil
}

func workerFilesFixture(t *testing.T) (*filesFixture, *core.Core, *fileWorker) {
	f := newFilesFixture(t)
	f.sql(t, `INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,5,'fake','idle',0,0)`)
	m := &session.Machine{Store: f.files.Store}
	w := &fileWorker{m: m}
	f.files.Copies = &attachments.Manager{Root: f.root, Store: f.files.Store}
	c := &core.Core{Store: f.files.Store, Machine: m, Runner: w, Attachments: f.files.Copies, Log: f.files.Log, Agent: "fake",
		People: people.New([]people.Person{{Name: "sv", IDs: []string{ID("c1")}}}, "owner", map[string][]string{"c1": {"sv"}}),
		Scopes: map[string]core.Scope{"c1": {Enabled: true, Owner: "chat"}}, Owners: map[string]control.ScopeOwner{"chat": &fileOwner{}}, Workspaces: fileWorkspace{dir: t.TempDir()}}
	return f, c, w
}

func workerFilesInput(t *testing.T, f *filesFixture) (control.Input, map[string][]byte) {
	t.Helper()
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data := map[string][]byte{"notes/mockup.png": picture.Bytes(), "notes/brief.md": []byte("# Private brief\nCompare the mockup.\n")}
	for path, b := range data {
		put(t, f.dir, path, string(b))
	}
	return control.Input{Text: "compare these files", ScopeFiles: []string{"notes/mockup.png", "notes/brief.md"}}, data
}

func checkWorkerCopies(t *testing.T, f *filesFixture, in control.Input, data map[string][]byte) {
	t.Helper()
	if len(in.Files) != len(data) {
		t.Fatalf("delivered files %+v", in.Files)
	}
	for _, file := range in.Files {
		b, err := os.ReadFile(file.Path)
		if err != nil || !bytes.Equal(b, data[file.Name]) {
			t.Fatalf("copy %q differs: %v", file.Name, err)
		}
		st, err := os.Stat(file.Path)
		if err != nil || st.Mode().Perm()&0222 != 0 || !strings.Contains(file.Path, filepath.Join("state", "sessions")) || strings.HasPrefix(file.Path, f.dir+string(os.PathSeparator)) {
			t.Fatalf("copy is not private and read-only: %+v %v", file, err)
		}
		if file.SHA256 != fmt.Sprintf("%x", sha256.Sum256(b)) || file.Size != int64(len(b)) || !strings.Contains(in.Text, file.SHA256) || !strings.Contains(control.FileLines(in.Files), file.Path) {
			t.Fatalf("missing metadata/location: %+v", file)
		}
	}
}

func TestWorkerScopeFilesStartAndSend(t *testing.T) {
	f, c, w := workerFilesFixture(t)
	in, data := workerFilesInput(t, f)
	api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	id, err := api.Start(context.Background(), control.StartRequest{Key: "start", Scope: "c1", Repo: "https://example.com/r.git", Input: in})
	if err != nil || len(w.starts) != 1 {
		t.Fatalf("start: %d %v", id, err)
	}
	checkWorkerCopies(t, f, w.starts[0].Input, data)
	if err := c.Machine.Apply(context.Background(), w.starts[0].Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.TurnEnded}}); err != nil {
		t.Fatal(err)
	}
	if err := api.Send(context.Background(), id, "send", in, control.Refuse); err != nil {
		t.Fatal(err)
	}
	if len(w.sends) != 1 {
		t.Fatalf("sends %d", len(w.sends))
	}
	checkWorkerCopies(t, f, w.sends[0], data)
	rows, err := c.Store.DB.Query(`SELECT data FROM events WHERE kind='input'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		count++
		if strings.Contains(raw, f.root) || strings.Contains(raw, "# Private brief") || !strings.Contains(raw, `"sha256"`) || !strings.Contains(raw, `"size"`) {
			t.Fatalf("unsafe/incomplete input event %s", raw)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("input events %d", count)
	}
}

func TestWorkerScopeFilesRefuseBeforeStartOrSend(t *testing.T) {
	for _, bad := range []string{"../outside", "/absolute", "docs/private.md", "Docs/private.md", "notes", "notes/link", "alias/secret", "notes/hard", "notes/large", "notes/fifo", "notes/bad.png", "too many", "too much"} {
		t.Run(bad, func(t *testing.T) {
			f, c, w := workerFilesFixture(t)
			put(t, f.dir, "notes/good.md", "good")
			put(t, f.dir, "docs/private.md", "docs")
			put(t, f.dir, "Docs/private.md", "case alias")
			put(t, f.outside, "secret", "outside")
			put(t, f.outside, "hard-target", "outside hard link")
			if err := os.Symlink(filepath.Join(f.outside, "secret"), filepath.Join(f.dir, "notes/link")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.outside, filepath.Join(f.dir, "alias")); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(f.outside, "hard-target"), filepath.Join(f.dir, "notes/hard")); err != nil {
				t.Fatal(err)
			}
			put(t, f.dir, "notes/large", strings.Repeat("x", attachments.FileLimit+1))
			put(t, f.dir, "notes/bad.png", "not an image")
			if err := makeWorkerFIFO(filepath.Join(f.dir, "notes/fifo")); err != nil {
				t.Fatal(err)
			}
			paths := []string{"notes/good.md", bad}
			if bad == "too many" {
				paths = make([]string, 11)
				for i := range paths {
					paths[i] = "notes/good.md"
				}
			}
			if bad == "too much" {
				put(t, f.dir, "notes/full", strings.Repeat("x", attachments.FileLimit))
				paths = []string{"notes/full", "notes/full", "notes/full"}
			}
			api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
			plain, err := api.Start(context.Background(), control.StartRequest{Key: "plain", Scope: "c1", Repo: "https://example.com/r.git", Input: control.Input{Text: "plain"}})
			if err != nil {
				t.Fatal(err)
			}
			in := control.Input{Text: "do not deliver", ScopeFiles: paths}
			if _, err := api.Start(context.Background(), control.StartRequest{Key: "bad", Scope: "c1", Repo: "https://example.com/r.git", Input: in}); err == nil {
				t.Fatal("bad start accepted")
			}
			if err := api.Send(context.Background(), plain, "bad", in, control.Refuse); err == nil {
				t.Fatal("bad send accepted")
			}
			if len(w.starts) != 1 || len(w.sends) != 0 {
				t.Fatal("refused files reached worker")
			}
			var n int
			if err := c.Store.DB.QueryRow(`SELECT count(*) FROM input_attachments`).Scan(&n); err != nil || n != 0 {
				t.Fatalf("partial preparation: %d %v", n, err)
			}
		})
	}
}

func TestWorkerScopeFilesProposalRetainsExactCopies(t *testing.T) {
	f, c, w := workerFilesFixture(t)
	in, data := workerFilesInput(t, f)
	api := f.files.API(c.As(Caller("c1", filesOwn, Propose)), "c1", filesOwn)
	_, err := api.Start(context.Background(), control.StartRequest{Key: "proposal", Scope: "c1", Repo: "https://example.com/r.git", Input: in})
	var p *control.Proposed
	if !errors.As(err, &p) || len(w.starts) != 0 {
		t.Fatalf("proposal: %v", err)
	}
	put(t, f.dir, "notes/brief.md", "changed after proposal")
	var handle, raw string
	if err := c.Store.DB.QueryRow(`SELECT handle,call FROM proposals WHERE id=?`, p.Number).Scan(&handle, &raw); err != nil {
		t.Fatal(err)
	}
	var durable map[string]any
	if json.Unmarshal([]byte(raw), &durable) != nil || durable["attachments"] == nil || !strings.Contains(raw, fmt.Sprintf("%x", sha256.Sum256(data["notes/brief.md"]))) {
		t.Fatalf("proposal lost snapshot: %s", raw)
	}
	owner := c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead | control.OpAnswer})
	c.Attachments = &attachments.Manager{Root: f.root, Store: c.Store} // fresh resolver after restart
	if err := owner.Answer(context.Background(), control.RequestID(handle), control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if len(w.starts) != 1 {
		t.Fatalf("approved starts %d", len(w.starts))
	}
	checkWorkerCopies(t, f, w.starts[0].Input, data)
}

func TestWorkerScopeFilesCannotBypassAuthorityOrPlacement(t *testing.T) {
	f, c, w := workerFilesFixture(t)
	in, _ := workerFilesInput(t, f)
	caller := c.As(Caller("c1", filesOwn, Act))
	request := control.StartRequest{Key: "guard", Scope: "c1", Repo: "https://example.com/r.git", Input: in}
	if _, err := caller.Start(context.Background(), request); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("core accepted unresolved paths: %v", err)
	}
	if err := caller.Send(context.Background(), filesOwn, "guard", in, control.Refuse); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("core accepted unresolved send: %v", err)
	}
	api := f.files.API(caller, "c1", filesOwn)
	request.Machine = "remote"
	if _, err := api.Start(context.Background(), request); err == nil {
		t.Fatal("remote start accepted")
	}
	wrong := f.files.API(caller, "c1", filesOther)
	request.Machine = ""
	if _, err := wrong.Start(context.Background(), request); err == nil {
		t.Fatal("another scope's directory accepted")
	}
	sv := &Sessions{Core: c, Log: c.Log, Files: f.files, Scopes: map[string]Scope{"c1": {Autonomy: Watch}}}
	if _, err := sv.API("c1", filesOwn).Start(context.Background(), request); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("watch start: %v", err)
	}
	if err := api.Send(context.Background(), filesOwn, "self", in, control.Refuse); err == nil {
		t.Fatal("confined target accepted")
	}
	var n int
	if err := c.Store.DB.QueryRow(`SELECT count(*) FROM input_attachments`).Scan(&n); err != nil || n != 0 || len(w.starts) != 0 || len(w.sends) != 0 {
		t.Fatalf("guard leaked a copy/input: %d %v", n, err)
	}
}

func TestWorkerScopeFilesFailedApprovalCreatesNoWorker(t *testing.T) {
	for _, failure := range []string{"changed snapshot", "recovery full"} {
		t.Run(failure, func(t *testing.T) {
			f, c, w := workerFilesFixture(t)
			in, _ := workerFilesInput(t, f)
			api := f.files.API(c.As(Caller("c1", filesOwn, Propose)), "c1", filesOwn)
			_, err := api.Start(context.Background(), control.StartRequest{Key: "proposal", Scope: "c1", Repo: "https://example.com/r.git", Input: in})
			var proposal *control.Proposed
			if !errors.As(err, &proposal) {
				t.Fatal(err)
			}
			if failure == "changed snapshot" {
				var path string
				if err := c.Store.DB.QueryRow(`SELECT path FROM input_attachments WHERE session_id=1 AND ordinal>=0 ORDER BY ordinal LIMIT 1`).Scan(&path); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, 0400); err != nil {
					t.Fatal(err)
				}
			} else {
				dir := filepath.Join(f.root, "state", ".attachment-rollbacks", "1", "retained")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				file, err := os.Create(filepath.Join(dir, "unrecorded"))
				if err != nil {
					t.Fatal(err)
				}
				if err := file.Truncate(attachments.SessionLimit); err != nil {
					t.Fatal(err)
				}
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			var handle string
			if err := c.Store.DB.QueryRow(`SELECT handle FROM proposals WHERE id=?`, proposal.Number).Scan(&handle); err != nil {
				t.Fatal(err)
			}
			owner := c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpAnswer})
			if err := owner.Answer(context.Background(), control.RequestID(handle), control.Answer{Allow: true}); err != nil {
				t.Fatal(err)
			}
			var state string
			if err := c.Store.DB.QueryRow(`SELECT state FROM proposals WHERE id=?`, proposal.Number).Scan(&state); err != nil {
				t.Fatal(err)
			}
			var threads, sessions int
			if err := c.Store.DB.QueryRow(`SELECT count(*) FROM threads`).Scan(&threads); err != nil {
				t.Fatal(err)
			}
			if err := c.Store.DB.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil {
				t.Fatal(err)
			}
			if state != "failed" || len(w.starts) != 0 || threads != 3 || sessions != 1 {
				t.Fatalf("failed approval created worker: state=%s starts=%d threads=%d sessions=%d", state, len(w.starts), threads, sessions)
			}
		})
	}
}

func TestWorkerScopeFilesRollbackCleansCopiesAfterLaterStoreFailure(t *testing.T) {
	f, c, w := workerFilesFixture(t)
	in, _ := workerFilesInput(t, f)
	f.sql(t, `CREATE TRIGGER fail_created BEFORE INSERT ON events WHEN NEW.kind='thread_created' BEGIN SELECT RAISE(ABORT,'injected'); END`)
	api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	if id, err := api.Start(context.Background(), control.StartRequest{Key: "failed", Scope: "c1", Repo: "https://example.com/r.git", Input: in}); err == nil || id != 0 {
		t.Fatalf("store failure accepted: %d %v", id, err)
	}
	dir := filepath.Join(f.root, "state", "sessions", "2", "attachments")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 || len(w.starts) != 0 {
		t.Fatalf("rollback leaked copies/worker: %v %v", entries, err)
	}
	f.sql(t, `DROP TRIGGER fail_created`)
	if _, err := api.Start(context.Background(), control.StartRequest{Key: "retry", Scope: "c1", Repo: "https://example.com/r.git", Input: in}); err != nil || len(w.starts) != 1 {
		t.Fatalf("retry could not use clean session ID: %v", err)
	}
}

func TestWorkerScopeFileResidueSkipsNumberWithoutBlockingPlainStart(t *testing.T) {
	f, c, w := workerFilesFixture(t)
	path := "state/sessions/2/attachments/unknown"
	put(t, f.root, path, "another scope's retained work")
	api := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	if id, err := api.Start(context.Background(), control.StartRequest{Key: "plain", Scope: "c1", Repo: "https://example.com/r.git", Input: control.Input{Text: "plain"}}); err != nil || id == 0 || len(w.starts) != 1 || w.starts[0].Session == 2 {
		t.Fatalf("plain start blocked or inherited stale state: %d %v", id, err)
	}
	if b, err := os.ReadFile(filepath.Join(f.root, path)); err != nil || string(b) != "another scope's retained work" {
		t.Fatal("retained data changed", err)
	}
}

// A supervisor session hands out more than its storage limit over its life:
// snapshots that no pending proposal or undelivered input needs are reclaimed,
// those that one does are kept, and a full storage is named in the refusal.
func TestWorkerScopeFilesReclaimDeliveredSnapshots1898(t *testing.T) {
	// Bytes the origin cannot release, leaving it budget bytes of room:
	// unrecorded attachment bytes, or copies kept for recovery after a
	// failed start, which share the origin's budget.
	for name, held := range map[string][]string{
		"attachments": {"sessions", "1", "attachments"},
		"recovery":    {".attachment-rollbacks", "1", "retained"},
	} {
		t.Run(name, func(t *testing.T) { reclaimDeliveredSnapshots(t, held) })
	}
}

func reclaimDeliveredSnapshots(t *testing.T, held []string) {
	f, c, w := workerFilesFixture(t)
	f.files.Copies.Referenced = c.CopyReferenced
	ctx := context.Background()
	const budget = 64 << 10
	dir := filepath.Join(append([]string{f.root, "state"}, held...)...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	filler, err := os.Create(filepath.Join(dir, "filler"))
	if err == nil {
		err = errors.Join(filler.Truncate(attachments.SessionLimit-budget), filler.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	file := func(name string, fill byte, size int) control.Input {
		put(t, f.dir, "notes/"+name, strings.Repeat(string(fill), size))
		return control.Input{Text: "read " + name, ScopeFiles: []string{"notes/" + name}}
	}
	request := func(key string, in control.Input) control.StartRequest {
		return control.StartRequest{Key: key, Scope: "c1", Repo: "https://example.com/r.git", Input: in}
	}
	propose := f.files.API(c.As(Caller("c1", filesOwn, Propose)), "c1", filesOwn)
	act := f.files.API(c.As(Caller("c1", filesOwn, Act)), "c1", filesOwn)
	_, err = propose.Start(ctx, request("pending", file("pending.md", 'p', 10<<10)))
	var proposal *control.Proposed
	if !errors.As(err, &proposal) {
		t.Fatal(err)
	}
	handed := 0
	for i := range 8 {
		if _, err := act.Start(ctx, request(fmt.Sprint("start", i), file(fmt.Sprint("brief", i, ".md"), byte('a'+i), 10<<10))); err != nil {
			t.Fatalf("handoff %d after %d bytes: %v", i, handed, err)
		}
		handed += 10 << 10
	}
	if handed <= budget || len(w.starts) != 8 {
		t.Fatalf("handed %d bytes in %d starts", handed, len(w.starts))
	}
	var handle string
	if err := c.Store.DB.QueryRow(`SELECT handle FROM proposals WHERE id=?`, proposal.Number).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	owner := c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead | control.OpAnswer})
	if err := owner.Answer(ctx, control.RequestID(handle), control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if len(w.starts) != 9 {
		t.Fatal("the pending proposal's files were not kept")
	}
	checkWorkerCopies(t, f, w.starts[8].Input, map[string][]byte{"notes/pending.md": bytes.Repeat([]byte{'p'}, 10<<10)})
	// Pending proposals keep their files until the storage is full.
	for i := range 6 {
		_, err = propose.Start(ctx, request(fmt.Sprint("proposal", i), file(fmt.Sprint("later", i, ".md"), byte('A'+i), 20<<10)))
		if !errors.As(err, &proposal) {
			break
		}
	}
	if err == nil || !strings.Contains(err.Error(), "storage limit (100 MB)") {
		t.Fatalf("refusal does not name the storage limit: %v", err)
	}
}
