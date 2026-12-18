package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/wire"
)

func localTaskFixture(t *testing.T) (context.Context, string, *desktopstate.State) {
	t.Helper()
	parent, err := os.MkdirTemp("/tmp", "desktop-local-task-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(parent) })
	root := filepath.Join(parent, "default")
	r, err := desktopsetup.LocalRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	root = r.Name()
	r.Close()
	s, err := desktopstate.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return context.Background(), root, s
}

type localTaskAPI struct {
	control.API
	calls []control.StartRequest
	fail  error
	id    control.ThreadID
}

func TestDesktopAgentRefusalAcrossRealWirePreservesDraftWithoutInventedErrorCode(t *testing.T) {
	t.Parallel()
	ctx, root, _ := localTaskFixture(t)
	api := &localTaskAPI{fail: control.ErrUnknownAgent}
	server, err := wire.Listen(root, api, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- server.Serve(serveCtx) }()
	defer func() { cancel(); server.Close(); <-done }()
	client, err := wire.Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Start(ctx, control.StartRequest{}); err == nil || errors.Is(err, control.ErrUnknownAgent) {
		t.Fatal("fixture must exercise generic wire error", err)
	}
	d, _, _ := taskCall(t, ctx, root, desktopTaskRequest{Action: "load"}, true, nil, nil)
	d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "Keep this draft for explicit retry"}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, client, nil)
	if err != nil || status != "execution_unavailable" || got.Text != d.Text || got.Thread != 0 {
		t.Fatal(got, status, err)
	}
}

func (a *localTaskAPI) Start(_ context.Context, r control.StartRequest) (control.ThreadID, error) {
	a.calls = append(a.calls, r)
	return a.id, a.fail
}

func taskCall(t *testing.T, ctx context.Context, root string, request desktopTaskRequest, available bool, api control.API, dialErr error) (desktopDraft, string, error) {
	t.Helper()
	b, _ := json.Marshal(request)
	var out bytes.Buffer
	err := desktopTaskRequestMain(ctx, root, bytes.NewReader(b), &out, func(string) (control.API, func(), error) { return api, func() {}, dialErr }, func() bool { return available })
	var result struct {
		Draft  desktopDraft `json:"draft"`
		Status string       `json:"status"`
	}
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &result)
	}
	return result.Draft, result.Status, err
}

func TestDesktopLocalDraftWithoutAgentPersistsAndUsesNoRepositoryOrDiscord(t *testing.T) {
	t.Parallel()
	ctx, root, s := localTaskFixture(t)
	d, _, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "load"}, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "Write a short local note"}, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, false, nil, errors.New("must not dial"))
	if err != nil || status != "needs_agent" {
		t.Fatal(status, err)
	}
	reopened, err := desktopstate.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var retained desktopDraft
	if err := reopened.LocalRecord(ctx, "draft", &retained); err != nil || retained != d {
		t.Fatal(retained, err)
	}
	var n int
	if err := s.LocalRecord(ctx, "request:"+d.Key, &n); err == nil {
		t.Fatal("agent refusal created an execution")
	}
	api := &localTaskAPI{id: 7}
	accepted, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, api, nil)
	if err != nil || status != "started" || accepted.Thread != 7 || len(api.calls) != 1 {
		t.Fatal(accepted, status, err)
	}
	call := api.calls[0]
	if call.Repo != "" || call.Scope != desktopLocalScope || call.Input.Text != d.Text {
		t.Fatal(call)
	}
	var p desktopstate.LocalWorkspace
	if err := s.LocalRecord(ctx, "workspace:"+call.Key, &p); err != nil || p.External || p.Verify() != nil {
		t.Fatal(p, err)
	}
	if entries, err := os.ReadDir(p.Path); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	// A second click navigates to the accepted task; it never replays input.
	if _, _, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, api, nil); err != nil || len(api.calls) != 1 {
		t.Fatal(err, api.calls)
	}
}

func TestDesktopMultibyteAndMarkupDraftsSurviveActualRecordEncodingAndReopen(t *testing.T) {
	t.Parallel()
	ctx, root, _ := localTaskFixture(t)
	// These are the composer's scalar/Go-JSON budgets, not a fake agent output.
	for _, text := range []string{strings.Repeat("日", 10922), strings.Repeat("🌱", 8192), strings.Repeat("<", 8000), strings.Repeat(">&\u2028\u2029", 2000)} {
		d, _, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "new"}, false, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: text, Repository: strings.Repeat("&", 2048)}, false, nil, nil)
		if err != nil {
			t.Fatal("accepted composer input did not persist", err)
		}
		reopened, err := desktopstate.Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		var saved desktopDraft
		err = reopened.LocalRecord(ctx, "draft", &saved)
		reopened.Close()
		if err != nil || saved != d || saved.Text != text {
			t.Fatal("draft changed on reopen", err)
		}
	}
}

func TestDesktopEditedFailedAttemptCannotReuseEarlierFolderOrText(t *testing.T) {
	t.Parallel()
	ctx, root, s := localTaskFixture(t)
	a, b := filepath.Join(root, "folder-a"), filepath.Join(root, "folder-b")
	for _, p := range []string{a, b} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(p, "untracked"), []byte("retain"), 0600)
	}
	ka, err := s.ChooseLocalFolder(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := s.ChooseLocalFolder(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	d, _, _ := taskCall(t, ctx, root, desktopTaskRequest{Action: "load"}, true, nil, nil)
	d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "first", Folder: ka}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, nil, errors.New("isolated dial refusal")); err == nil {
		t.Fatal("dial did not fail")
	}
	var old desktopDraft
	if err := s.LocalRecord(ctx, "draft", &old); err != nil {
		t.Fatal(err)
	}
	if old.Attempt == "" {
		t.Fatal("uncertain attempt was not retained")
	}
	if _, err := s.PrepareLocalWorkspace(ctx, old.Attempt, kb); err == nil {
		t.Fatal("same receipt accepted a different folder")
	}
	d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "second", Folder: kb}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	api := &localTaskAPI{id: 8}
	if _, _, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, api, nil); err != nil {
		t.Fatal(err)
	}
	if len(api.calls) != 1 || api.calls[0].Key == old.Attempt || api.calls[0].Input.Text != "second" {
		t.Fatal(api.calls)
	}
	var before, after desktopstate.LocalWorkspace
	s.LocalRecord(ctx, "workspace:"+old.Attempt, &before)
	s.LocalRecord(ctx, "workspace:"+api.calls[0].Key, &after)
	if before.Path != a || after.Path != b {
		t.Fatal(before, after)
	}
	for _, p := range []string{a, b} {
		data, err := os.ReadFile(filepath.Join(p, "untracked"))
		if err != nil || string(data) != "retain" {
			t.Fatal(err)
		}
	}
}

type desktopFixtureRunner struct {
	core.Runner
	launches []core.Launch
}

type desktopFixtureAdopter struct {
	core.Workspaces
	calls int
}

func (a *desktopFixtureAdopter) Adopt(_ context.Context, _ control.ThreadID, p core.Placement) (string, bool, error) {
	a.calls++
	return p.Dir, true, nil
}

func (r *desktopFixtureRunner) Start(_ context.Context, l core.Launch) error {
	r.launches = append(r.launches, l)
	return nil
}

func TestDesktopURLFreeRequestUsesOrdinaryCoreAndVerifiedFolder(t *testing.T) {
	t.Parallel()
	ctx, root, s := localTaskFixture(t)
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	data, err := desktopLocalConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := instance.ParseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	fake := &desktopFixtureRunner{}
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, People: cfg.People, Agent: "fixture", Scopes: map[string]core.Scope{desktopLocalScope: {Enabled: true, Owner: desktopLocalClient}}, Owners: map[string]control.ScopeOwner{}, Runner: fake, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r := &runner.Runner{}
	closeLocal, err := configureDesktopLocalTasks(ctx, root, c, r)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLocal()
	d, _, _ := taskCall(t, ctx, root, desktopTaskRequest{Action: "load"}, true, nil, nil)
	d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "A real local task"}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	api := c.As(control.Caller{Principal: control.Principal(cfg.People.Owner()), May: control.OpRead | control.OpStart | control.OpSend, Scopes: []string{desktopLocalScope}})
	got, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, api, nil)
	if err != nil || status != "started" || got.Thread == 0 || len(fake.launches) != 1 {
		t.Fatal(got, status, err, fake.launches)
	}
	l := fake.launches[0]
	if l.Input.Text != d.Text || l.Dir == "" {
		t.Fatal(l)
	}
	var p desktopstate.LocalWorkspace
	if err := s.LocalRecord(ctx, "workspace:"+got.Attempt, &p); err != nil || l.Dir != p.Path {
		t.Fatal(p, l, err)
	}
	spec, err := r.PrepareSpec(ctx, l.Session, agent.Spec{Dir: l.Dir, Approvals: agent.AllowAll})
	if err != nil || spec.Approvals != agent.AskInChat {
		t.Fatal(spec, err)
	}
	// A changed directory identity fails before any real agent invocation.
	if err := os.Rename(p.Path, p.Path+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareSpec(ctx, l.Session, agent.Spec{Dir: l.Dir}); err == nil {
		t.Fatal("replacement directory admitted")
	}
	if _, err := (desktopRemover{state: s}).Remove(ctx, p.Path); err == nil {
		t.Fatal("local files reached generic remover")
	}
	// A stored task opened through the optional repository action must use
	// ordinary Git recovery, not a nonexistent local-directory receipt.
	delegate := &desktopFixtureAdopter{}
	w := desktopWorkspaces{Workspaces: delegate, state: s, store: st}
	if _, err := st.DB.ExecContext(ctx, `UPDATE threads SET repo='https://example.invalid/project.git' WHERE id=?`, int64(got.Thread)); err != nil {
		t.Fatal(err)
	}
	proof := core.Placement{Dir: "inert git placement", Dev: 1, Inode: 2}
	if dir, ok, err := w.Adopt(ctx, got.Thread, proof); err != nil || !ok || dir != proof.Dir || delegate.calls != 1 {
		t.Fatal(dir, ok, err, delegate.calls)
	}
	if _, err := st.DB.ExecContext(ctx, `UPDATE threads SET repo='' WHERE id=?`, int64(got.Thread)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.Adopt(ctx, got.Thread, proof); err == nil || delegate.calls != 1 {
		t.Fatal("invalid local proof fell through to Git", err)
	}
}

// openFolder asks the way the main process does after the renderer's "open
// folder" request: by task number only. It returns the path the main process
// would open.
func openFolder(t *testing.T, ctx context.Context, root string, thread control.ThreadID) (string, error) {
	t.Helper()
	b, _ := json.Marshal(desktopTaskRequest{Action: "open", Thread: thread})
	var out bytes.Buffer
	err := desktopTaskRequestMain(ctx, root, bytes.NewReader(b), &out, func(string) (control.API, func(), error) {
		return nil, nil, errors.New("open must not dial")
	}, func() bool { return true })
	var result struct {
		Path   string `json:"path"`
		Device string `json:"device"`
		Inode  string `json:"inode"`
	}
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &result)
	}
	if err == nil {
		st, statErr := os.Stat(result.Path)
		if statErr != nil {
			t.Fatal(statErr)
		}
		raw := st.Sys().(*syscall.Stat_t)
		if result.Device != strconv.FormatUint(uint64(raw.Dev), 10) || result.Inode != strconv.FormatUint(uint64(raw.Ino), 10) {
			t.Fatal("main process did not receive the verified folder identity")
		}
	}
	return result.Path, err
}

func TestDesktopOpenFolderResolvesOnlyTheBoundTasksRecordedFolder(t *testing.T) {
	ctx, root, s := localTaskFixture(t)
	d, _, _ := taskCall(t, ctx, root, desktopTaskRequest{Action: "load"}, true, nil, nil)
	chosen := filepath.Join(filepath.Dir(root), "chosen")
	if err := os.Mkdir(chosen, 0o700); err != nil {
		t.Fatal(err)
	}
	key, err := s.ChooseLocalFolder(ctx, chosen)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "Use my folder", Folder: key}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openFolder(t, ctx, root, 7); err == nil {
		t.Fatal("a folder opened before any task started")
	}
	d, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, &localTaskAPI{id: 7}, nil)
	if err != nil || status != "started" {
		t.Fatal(status, err)
	}
	want, err := filepath.EvalSymlinks(chosen)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := openFolder(t, ctx, root, 7); err != nil || got != want {
		t.Fatalf("selected folder: got %q, %v; want %q", got, err, want)
	}
	for _, other := range []control.ThreadID{0, 6, 8} {
		if got, err := openFolder(t, ctx, root, other); err == nil || got != "" {
			t.Fatalf("thread %d is not bound to the folder: %q", other, got)
		}
	}
	// A folder replaced after the task started is refused and kept.
	if err := os.Rename(chosen, chosen+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(chosen, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := openFolder(t, ctx, root, 7); err == nil || got != "" {
		t.Fatalf("a replaced folder opened: %q", got)
	}
	if _, err := os.Stat(chosen + "-moved"); err != nil {
		t.Fatal("the original folder was touched", err)
	}
	// A new draft takes over the binding; the earlier task is no longer openable.
	if _, _, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "new"}, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := openFolder(t, ctx, root, 7); err == nil || got != "" {
		t.Fatalf("a replaced draft's task opened: %q", got)
	}
}

func TestDesktopOpenFolderOpensThePrivateWorkspaceButNeverARepository(t *testing.T) {
	ctx, root, _ := localTaskFixture(t)
	d, _, _ := taskCall(t, ctx, root, desktopTaskRequest{Action: "load"}, true, nil, nil)
	d, _, _ = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "No folder chosen"}, true, nil, nil)
	if _, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, &localTaskAPI{id: 4}, nil); err != nil || status != "started" {
		t.Fatal(status, err)
	}
	got, err := openFolder(t, ctx, root, 4)
	if err != nil || !strings.HasPrefix(got, root) && !strings.HasPrefix(got, mustReal(t, root)) {
		t.Fatalf("private workspace: %q, %v", got, err)
	}
	// A repository task has no local folder to open, whatever its number.
	d, _, _ = taskCall(t, ctx, root, desktopTaskRequest{Action: "new"}, true, nil, nil)
	d, _, _ = taskCall(t, ctx, root, desktopTaskRequest{Action: "save", Key: d.Key, Text: "Clone", Repository: "https://example.test/synthetic.git"}, true, nil, nil)
	if _, status, err := taskCall(t, ctx, root, desktopTaskRequest{Action: "start", Key: d.Key}, true, &localTaskAPI{id: 5}, nil); err != nil || status != "started" {
		t.Fatal(status, err)
	}
	if got, err := openFolder(t, ctx, root, 5); err == nil || got != "" {
		t.Fatalf("a repository task opened a folder: %q", got)
	}
}

func mustReal(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
