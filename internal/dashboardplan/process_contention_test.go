package dashboardplan

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/instance"
)

const contentionRoleEnv = "HATAORI_DASHBOARDPLAN_CONTENTION_ROLE"
const contentionDirEnv = "HATAORI_DASHBOARDPLAN_CONTENTION_DIR"
const contentionWait = 30 * time.Second

type contentionReport struct {
	Phase    string
	Saved    Request
	Terminal Request
}

// The inputs and pipe messages are normalized test fixtures, not external
// service or agent output. The same contender process retries only after the
// parent has observed the owner's explicit Close and successful process exit.
func TestRepositoryContentionChild(t *testing.T) {
	role := os.Getenv(contentionRoleEnv)
	if role == "" {
		t.Skip("helper of TestRepositoryProcessContention")
	}
	dir := os.Getenv(contentionDirEnv)
	binding := Binding{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)}
	id, terminalID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	expires := now.Add(time.Hour)
	plan := func(url string) instance.RemoteDashboardPlan {
		p, err := instance.PlanRemoteDashboard([]byte(source), instance.RemoteDashboardChoice{
			Route: instance.RemoteRouteHTTPS, Device: instance.RemoteDevicePhone, URL: url,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	original, next := plan("https://dashboard.example"), plan("https://next.example")
	pipe := os.NewFile(3, "contention reports")
	defer pipe.Close()
	report := func(r contentionReport) {
		if err := json.NewEncoder(pipe).Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	commands := json.NewDecoder(os.Stdin)
	await := func(want string) {
		var got string
		if err := commands.Decode(&got); err != nil || got != want {
			t.Fatalf("command = %q, %v; want %q", got, err, want)
		}
	}
	open := func() *Repository {
		r, err := Open(dir, binding.Instance)
		if err != nil {
			t.Fatal("open retained repository:", err)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	load := func(r *Repository, id string, revision uint64) Request {
		p, err := r.Load(binding, id, revision, []byte(source), now)
		if err != nil {
			t.Fatal("load retained request:", err)
		}
		return p
	}
	var r *Repository
	switch role {
	case "owner":
		r = open()
		saved, err := r.Save(binding, id, 0, []byte(source), original, expires, now)
		if err != nil {
			t.Fatal(err)
		}
		terminal, err := r.Save(binding, terminalID, 0, []byte(source), original, expires, now)
		if err != nil {
			t.Fatal(err)
		}
		status, err := r.Cancel(binding, terminalID, terminal.Revision, now)
		if err != nil {
			t.Fatal(err)
		}
		report(contentionReport{"owned", saved, load(r, terminalID, status.Revision)})
	case "contender":
		other, err := Open(dir, binding.Instance)
		if other != nil {
			other.Close()
		}
		if !errors.Is(err, ErrLocked) || other != nil {
			t.Fatalf("competing Open = %v, %v; want nil, ErrLocked", other, err)
		}
		report(contentionReport{Phase: "locked"})
		await("reopen")
		r = open()
		saved, terminal := load(r, id, 1), load(r, terminalID, 2)
		report(contentionReport{"retained", saved, terminal})
		await("advance")
		updated, err := r.Save(binding, id, saved.Revision, []byte(source), next, expires, now)
		want := saved
		want.Revision++
		want.Plan = next
		if err != nil || updated != want {
			t.Fatalf("current revision update = %+v, %v; want %+v", updated, err, want)
		}
		report(contentionReport{"advanced", updated, load(r, terminalID, terminal.Revision)})
		await("refuse")
		// Use a different plan from the accepted update, so the stale save
		// cannot be mistaken for an idempotent retry.
		for _, revision := range []uint64{0, saved.Revision} {
			if _, err := r.Save(binding, id, revision, []byte(source), original, expires, now); !errors.Is(err, ErrConflict) {
				t.Fatalf("stale Save(%d) = %v; want ErrConflict", revision, err)
			}
		}
		if _, err := r.Load(binding, id, saved.Revision, []byte(source), now); !errors.Is(err, ErrConflict) {
			t.Fatal("stale Load:", err)
		}
		if _, err := r.Cancel(binding, id, saved.Revision, now); !errors.Is(err, ErrConflict) {
			t.Fatal("stale Cancel:", err)
		}
		if _, err := r.Save(binding, terminalID, terminal.Revision, []byte(source), next, expires, now); !errors.Is(err, ErrInactive) {
			t.Fatal("revived cancelled request:", err)
		}
		if _, err := r.Save(binding, terminalID, 0, []byte(source), original, expires, now); !errors.Is(err, ErrConflict) {
			t.Fatal("recreated cancelled request:", err)
		}
		report(contentionReport{"refused", load(r, id, updated.Revision), load(r, terminalID, terminal.Revision)})
	default:
		t.Fatal("unknown child role:", role)
	}
	await("close")
	if err := r.Close(); err != nil {
		t.Fatal("explicit Close:", err)
	}
	report(contentionReport{Phase: "closed"})
}

type contentionProcess struct {
	stdin   io.WriteCloser
	pipe    *os.File
	reports *json.Decoder
	done    chan struct{}
	waitErr error
}

func startContentionProcess(t *testing.T, role, dir string) *contentionProcess {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { read.Close() })
	defer write.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRepositoryContentionChild$", "-test.count=1", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), contentionRoleEnv+"="+role, contentionDirEnv+"="+dir)
	cmd.ExtraFiles = []*os.File{write}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close() })
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &contentionProcess{stdin: stdin, pipe: read, reports: json.NewDecoder(read), done: make(chan struct{})}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		cancel() // Kill only this test-owned child if it is still running.
		select {
		case <-p.done:
		case <-time.After(contentionWait):
			t.Errorf("child %d was not reaped", cmd.Process.Pid)
		}
	})
	return p
}

func (p *contentionProcess) command(t *testing.T, command string) {
	t.Helper()
	if err := json.NewEncoder(p.stdin).Encode(command); err != nil {
		t.Fatal("send child command:", err)
	}
}

func (p *contentionProcess) report(t *testing.T, phase string) contentionReport {
	t.Helper()
	if err := p.pipe.SetReadDeadline(time.Now().Add(contentionWait)); err != nil {
		t.Fatal(err)
	}
	var report contentionReport
	if err := p.reports.Decode(&report); err != nil || report.Phase != phase {
		t.Fatalf("child report = %+v, %v; want %s", report, err, phase)
	}
	return report
}

func (p *contentionProcess) close(t *testing.T) {
	t.Helper()
	p.command(t, "close")
	p.report(t, "closed")
	select {
	case <-p.done:
		if p.waitErr != nil {
			t.Fatal("child exit:", p.waitErr)
		}
	case <-time.After(contentionWait):
		t.Fatal("child did not exit after explicit Close")
	}
}

func TestRepositoryProcessContention(t *testing.T) {
	f := newFixture(t)
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}
	owner := startContentionProcess(t, "owner", f.dir)
	owned := owner.report(t, "owned")
	wantSaved := Request{ID: f.id, Binding: f.b, Revision: 1, Plan: f.plan, State: Unverified, ExpiresMS: f.expires.UnixMilli()}
	wantTerminal := wantSaved
	wantTerminal.ID, wantTerminal.Revision, wantTerminal.State = strings.Repeat("b", 32), 2, Cancelled
	if owned.Saved != wantSaved || owned.Terminal != wantTerminal {
		t.Fatalf("owner retained unexpected requests: %+v", owned)
	}
	// Both inside and outside sentinels are test-owned, normalized fixtures.
	outside := filepath.Join(t.TempDir(), "outside")
	for path, data := range map[string]string{
		outside: "outside sentinel", filepath.Join(f.dir, "sentinel"): "private sentinel",
		filepath.Join(f.dir, ".plans-"+strings.Repeat("c", 32)): `{"partial":`,
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() map[string]string {
		t.Helper()
		entries, err := os.ReadDir(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{}
		for _, entry := range entries {
			data, err := os.ReadFile(filepath.Join(f.dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			files[entry.Name()] = string(data)
		}
		data, err := os.ReadFile(outside)
		if err != nil {
			t.Fatal(err)
		}
		files["../outside"] = string(data)
		return files
	}
	unchanged := func(want map[string]string) {
		t.Helper()
		if got := snapshot(); !reflect.DeepEqual(got, want) {
			t.Fatalf("repository or sentinel bytes changed:\ngot %v\nwant %v", got, want)
		}
	}
	before := snapshot()
	contender := startContentionProcess(t, "contender", f.dir)
	contender.report(t, "locked")
	unchanged(before)
	owner.close(t)
	unchanged(before)
	contender.command(t, "reopen")
	retained := contender.report(t, "retained")
	if retained.Saved != owned.Saved || retained.Terminal != owned.Terminal {
		t.Fatal("ownership handoff changed the retained requests:", retained)
	}
	unchanged(before)
	contender.command(t, "advance")
	advanced := contender.report(t, "advanced")
	wantSaved.Revision++
	wantSaved.Plan = f.choice("https://next.example")
	if advanced.Saved != wantSaved || advanced.Terminal != wantTerminal {
		t.Fatal("update changed more than the current request revision:", advanced)
	}
	afterAdvance := snapshot()
	if afterAdvance[journalName] == before[journalName] {
		t.Fatal("accepted update did not persist")
	}
	// Only the journal may change, retaining exactly these two requests.
	var j journal
	if err := json.Unmarshal([]byte(afterAdvance[journalName]), &j); err != nil ||
		j.Version != 1 || j.Instance != f.b.Instance || len(j.Requests) != 2 ||
		j.Requests[f.id] != wantSaved || j.Requests[wantTerminal.ID] != wantTerminal {
		t.Fatalf("unexpected updated journal: %+v, %v", j, err)
	}
	withoutJournal := func(files map[string]string) map[string]string {
		copy := make(map[string]string, len(files))
		for name, data := range files {
			if name != journalName {
				copy[name] = data
			}
		}
		return copy
	}
	if !reflect.DeepEqual(withoutJournal(afterAdvance), withoutJournal(before)) {
		t.Fatal("accepted update changed non-journal files")
	}
	contender.command(t, "refuse")
	refused := contender.report(t, "refused")
	if refused.Saved != wantSaved || refused.Terminal != wantTerminal {
		t.Fatal("refused operations changed retained requests:", refused)
	}
	unchanged(afterAdvance)
	contender.close(t)
	// Existing history also refuses explicit reinitialization; Open above
	// never falls back to Create when a competing owner holds the lock.
	if r, err := Create(f.dir, f.b.Instance); !errors.Is(err, ErrStorage) || r != nil {
		if r != nil {
			r.Close()
		}
		t.Fatalf("Create over retained history = %v, %v", r, err)
	}
	unchanged(afterAdvance)
	f.open()
	for _, want := range []Request{wantSaved, wantTerminal} {
		if got, err := f.r.Load(f.b, want.ID, want.Revision, []byte(source), f.now); err != nil || got != want {
			t.Fatalf("final retained request = %+v, %v; want %+v", got, err, want)
		}
	}
	unchanged(afterAdvance)
}
