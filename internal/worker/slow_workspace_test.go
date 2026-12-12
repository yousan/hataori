package worker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/workerproto"
)

// holdProof points the workspace's origin and the removal proof at a dumb HTTP
// copy of the fixture repository that answers nothing until release is called.
// started is closed when the proof's download first reaches it.
func (f *workspaceFixture) holdProof(dir string) (started <-chan struct{}, release func()) {
	f.t.Helper()
	f.git(f.repository, "update-server-info")
	reached, held := make(chan struct{}), make(chan struct{})
	var reachOnce, releaseOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		reachOnce.Do(func() { close(reached) })
		select {
		case <-held:
		case <-request.Context().Done():
			return
		}
		http.StripPrefix("/held.git", http.FileServer(http.Dir(f.repository))).ServeHTTP(w, request)
	}))
	release = func() { releaseOnce.Do(func() { close(held) }) }
	f.t.Cleanup(server.Close)
	f.t.Cleanup(release) // runs first: the server's Close waits for its handlers
	address := server.URL + "/held.git"
	f.git(dir, "config", "remote.origin.url", address)
	f.r.workspaceConfig.ProofDestinations = []ProofDestination{{Address: address, Machine: "independent-server", Path: "/held.git", Independent: true}}
	return reached, release
}

// dispatch sends one request on its own goroutine; the reply arrives on the
// channel. The test's context ends a request still running at cleanup, so the
// fixture's Close does not wait on it.
func (f *workspaceFixture) dispatch(m workerproto.Message) <-chan workerproto.Message {
	frame := testFrame(f.t, m)
	out := make(chan workerproto.Message, 1)
	ctx := f.t.Context()
	go func() { out <- f.r.Dispatch(ctx, f.connection, frame) }()
	return out
}

func waitReply(t *testing.T, what string, replies <-chan workerproto.Message, within time.Duration) workerproto.Message {
	t.Helper()
	select {
	case m := <-replies:
		return m
	case <-time.After(within):
		t.Fatalf("%s did not answer within %v", what, within)
		return workerproto.Message{}
	}
}

func replyReceipt(t *testing.T, m workerproto.Message) workerproto.Receipt {
	t.Helper()
	var rec workerproto.Receipt
	if m.Kind != "reply" || json.Unmarshal(m.Body, &rec) != nil {
		t.Fatalf("wanted a receipt, got %s %s", m.Kind, m.Body)
	}
	return rec
}

// A removal whose proof download is held open does not hold the resident:
// health and inventory answer within the main's probe bound, and another
// session's host takes input, while the removal's own run waits (#2211).
func TestWorkerSlowRemovalLeavesOtherRequestsAnswered(t *testing.T) {
	f := newWorkspaceFixture(t)
	handle := f.clone()
	dir, err := f.r.ownedWorkspace(f.target, handle)
	if err != nil {
		t.Fatal(err)
	}
	removing := f.target
	started, release := f.holdProof(dir)

	// Another session on the same worker, with its own running host. Its start
	// needs telemetry that is fresh by the fixture's clock.
	f.target = workerproto.Target{Thread: 8, Session: "session-other", Run: "run-other"}
	f.prepare()
	*f.now = time.Now().Add(time.Second)
	if rec := f.receipt(f.startRequest()); rec.State != "complete" {
		t.Fatal(rec)
	}
	f.waitReady()

	removal := f.request("remove", "remove-held", &removing, workerproto.Workspace{Workspace: handle})
	removed := f.dispatch(removal)
	select {
	case <-started:
	case m := <-removed:
		t.Fatalf("removal ended before its proof download: %s", m.Body)
	case <-time.After(30 * time.Second):
		t.Fatal("removal proof never reached the held destination")
	}

	health := f.dispatch(f.request("health", "", nil, workerproto.Empty{}))
	if m := waitReply(t, "health", health, 2*time.Second); m.Kind != "reply" {
		t.Fatalf("health: %s", m.Body)
	}
	inventory := f.dispatch(f.request("inventory", "", nil, workerproto.Empty{}))
	if m := waitReply(t, "inventory", inventory, 2*time.Second); m.Kind != "reply" {
		t.Fatalf("inventory: %s", m.Body)
	}
	input := f.dispatch(f.input("other session", "input-other"))
	if rec := replyReceipt(t, waitReply(t, "another session's input", input, 2*time.Second)); rec.State != "complete" {
		t.Fatalf("input: %+v", rec)
	}

	// The removing run's own requests wait for its removal, as before.
	status := f.dispatch(f.request("workspace_status", "", &removing, workerproto.Workspace{Workspace: handle}))
	select {
	case m := <-status:
		t.Fatalf("the removing run's request did not wait: %s", m.Body)
	case <-time.After(300 * time.Millisecond):
	}
	select {
	case m := <-removed:
		t.Fatalf("removal finished while its proof was held: %s", m.Body)
	default:
	}

	release()
	if rec := replyReceipt(t, waitReply(t, "removal", removed, 2*time.Minute)); rec.State != "complete" {
		t.Fatalf("removal: %+v", rec)
	}
	var st workerproto.WorkspaceStatus
	if m := waitReply(t, "workspace status", status, 5*time.Second); m.Kind != "reply" || json.Unmarshal(m.Body, &st) != nil || st.State != "trashed" {
		t.Fatalf("status after removal: %s", m.Body)
	}
}

// Two requests for one workspace never run together: while a removal waits on
// its proof, a second removal and a fetch of that workspace wait, and then find
// it gone. A repeat of the same removal returns its one receipt (#2211).
func TestWorkerConcurrentWorkspaceRequestsDoNotOverlap(t *testing.T) {
	f := newWorkspaceFixture(t)
	handle := f.clone()
	dir, err := f.r.ownedWorkspace(f.target, handle)
	if err != nil {
		t.Fatal(err)
	}
	started, release := f.holdProof(dir)
	first := f.removal(handle)
	removed := f.dispatch(first)
	select {
	case <-started:
	case m := <-removed:
		t.Fatalf("removal ended before its proof download: %s", m.Body)
	case <-time.After(30 * time.Second):
		t.Fatal("removal proof never reached the held destination")
	}
	repeat := f.dispatch(first)
	second := f.dispatch(f.request("remove", "remove-second", &f.target, workerproto.Workspace{Workspace: handle}))
	fetch := f.dispatch(f.request("fetch", "fetch-during", &f.target, workerproto.Workspace{Workspace: handle}))
	for _, c := range []<-chan workerproto.Message{repeat, second, fetch} {
		select {
		case m := <-c:
			t.Fatalf("a second request for the workspace ran during its removal: %s", m.Body)
		case <-time.After(300 * time.Millisecond):
		}
	}
	release()
	rec := replyReceipt(t, waitReply(t, "removal", removed, 2*time.Minute))
	if rec.State != "complete" || rec.Result == nil || rec.Result.Trash == "" {
		t.Fatalf("removal: %+v", rec)
	}
	if again := replyReceipt(t, waitReply(t, "repeated removal", repeat, 5*time.Second)); again.State != "complete" || again.Result == nil || again.Result.Trash != rec.Result.Trash {
		t.Fatalf("repeated removal: %+v", again)
	}
	// The workspace is in the trash by now, so both find no workspace at all.
	refused(t, waitReply(t, "second removal", second, 5*time.Second), "wrong_target")
	refused(t, waitReply(t, "fetch", fetch, 5*time.Second), "wrong_target")
	if n := len(f.r.state.Trashes); n != 1 {
		t.Fatalf("%d trash records, want 1", n)
	}
}

// Closing the resident while a removal waits on its proof keeps the resident
// lock until the removal has recorded its outcome (#2211).
func TestWorkerCloseWaitsForSlowRemoval(t *testing.T) {
	f := newWorkspaceFixture(t)
	handle := f.clone()
	dir, err := f.r.ownedWorkspace(f.target, handle)
	if err != nil {
		t.Fatal(err)
	}
	started, release := f.holdProof(dir)
	removed := f.dispatch(f.removal(handle))
	select {
	case <-started:
	case <-time.After(2 * time.Minute):
		t.Fatal("the removal never reached its proof")
	}
	// The second Close is the one a stopping worker makes after Serve returns.
	closed := make(chan error, 2)
	go func() { closed <- f.r.Close() }()
	go func() { closed <- f.r.Close() }()
	select {
	case <-closed:
		t.Fatal("resident closed while a removal was still running")
	case <-time.After(300 * time.Millisecond):
	}
	release()
	waitReply(t, "removal", removed, 2*time.Minute)
	for range 2 {
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("close did not finish after the removal")
		}
	}
	f.open()
	if rec := f.receipt(f.removal(handle)); rec.State != "complete" {
		t.Fatalf("removal after reopen: %+v", rec)
	}
}
