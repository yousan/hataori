package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/host"
)

// These tests exercise the real core, runner and temporary store, with no
// host/agent process, network connection or tmux server. Only the local
// terminal provider is fake; its PID inputs must stay machine-local.
type localHostTerms struct {
	mu    sync.Mutex
	owned [][]int
	keys  int
}

func (h *localHostTerms) record(pids []int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.owned = append(h.owned, slices.Clone(pids))
}

func (h *localHostTerms) List(_ context.Context, owned []int) ([]control.HostTerminal, error) {
	h.record(owned)
	return []control.HostTerminal{{Device: "local-terminal"}}, nil
}

func (h *localHostTerms) Screen(_ context.Context, _ string, owned []int) (string, bool, error) {
	h.record(owned)
	return "local screen", true, nil
}

func (h *localHostTerms) View(_ context.Context, _ string, owned []int) (control.HostView, bool, error) {
	h.record(owned)
	return control.HostView{Screen: "local screen"}, true, nil
}

func (h *localHostTerms) Check(_ context.Context, pane string, owned []int, _ bool) (*control.TmuxPane, bool, error) {
	h.record(owned)
	// %owned stands for a local agent's terminal. Other panes are ordinary
	// shells, even if a worker has reused a local process's numeric PID.
	return &control.TmuxPane{Pane: pane}, pane == "%owned" && slices.Contains(owned, 4321), nil
}

func (h *localHostTerms) Keys(context.Context, string, string, []control.HostKey) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.keys++
	return nil
}

func (*localHostTerms) NewBuffer() (string, error)               { return "fixture-buffer", nil }
func (*localHostTerms) DropBuffer(context.Context, string) error { return nil }

func hostOwnershipSession(t *testing.T, f *fixture, id int, machine any, state string, pid int, terminal bool) {
	t.Helper()
	spec, err := json.Marshal(host.Spec{Terminal: terminal})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,machine,created_at,updated_at)
		VALUES(?,'s',?,'owner',?,?,0,0)`, id, fmt.Sprint(id), state, machine); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,spec,host_pid,created_at,updated_at)
		VALUES(?,?,'fake',?,?,?,0,0)`, id, id, state, string(spec), pid); err != nil {
		t.Fatal(err)
	}
}

func localHostAPI(f *fixture, h *localHostTerms) control.API {
	f.core.HostTerms, f.core.HostInput = h, h
	return f.core.As(control.Caller{Principal: "owner", May: control.OpHost | control.OpHostInput})
}

func localHostReads(ctx context.Context) map[string]func(control.API) error {
	return map[string]func(control.API) error{
		"HostTerminals": func(a control.API) error { _, err := a.HostTerminals(ctx); return err },
		"HostScreen":    func(a control.API) error { _, err := a.HostScreen(ctx, "%1"); return err },
		"HostView":      func(a control.API) error { _, err := a.HostView(ctx, "%1"); return err },
	}
}

func TestRemoteSessionsDoNotBlockLocalHostTerminals(t *testing.T) {
	for _, state := range []string{"running", "failed"} {
		for _, terminal := range []bool{false, true} {
			for _, pid := range []int{0, 4321} {
				t.Run(fmt.Sprintf("%s/terminal=%t/pid=%d", state, terminal, pid), func(t *testing.T) {
					f := newFixture(t, options{})
					ctx := context.Background()
					h := &localHostTerms{}
					a := localHostAPI(f, h)
					// A verified local pipe session still excludes its host PID.
					hostOwnershipSession(t, f, 1, "local", state, 4321, false)
					dir := StateDir(f.root, 1)
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, host.SpecFile), []byte(`{"terminal":false}`), 0600); err != nil {
						t.Fatal(err)
					}
					if _, err := a.HostTerminals(ctx); err != nil {
						t.Fatal(err)
					}
					op, err := a.OperateHost(ctx, "%1")
					if err != nil {
						t.Fatal(err)
					}
					defer func() { op.End(); <-op.Done() }()
					if _, err := f.st.DB.Exec(`INSERT INTO machines(key,ssh,root,configured) VALUES('worker','fixture','fixture',1)`); err != nil {
						t.Fatal(err)
					}
					hostOwnershipSession(t, f, 2, "worker", state, pid, terminal)
					// The runner must continue refusing remote PID identities.
					if _, err := f.run.AttachedPIDs(ctx, 2); err == nil || !strings.Contains(err.Error(), "machine-local") {
						t.Fatalf("worker PID boundary changed: %v", err)
					}
					for name, read := range localHostReads(ctx) {
						if err := read(a); err != nil {
							t.Errorf("%s blocked by remote session: %v", name, err)
						}
					}
					if err := op.Send(ctx, []control.HostKey{{Text: "local input"}}); err != nil {
						t.Errorf("existing operation blocked by remote session: %v", err)
					}
					next, err := a.OperateHost(ctx, "%2")
					if err != nil {
						t.Errorf("new operation blocked by remote session: %v", err)
					} else {
						next.End()
						<-next.Done()
					}
					if own, err := a.OperateHost(ctx, "%owned"); err == nil || own != nil {
						if own != nil {
							own.End()
							<-own.Done()
						}
						t.Error("local agent terminal was operable")
					}
					op.End()
					<-op.Done()
					h.mu.Lock()
					defer h.mu.Unlock()
					if h.keys != 1 {
						t.Errorf("sent %d batches, want 1", h.keys)
					}
					for _, got := range h.owned {
						if !slices.Equal(got, []int{4321}) {
							t.Errorf("local ownership PIDs %v, want [4321]", got)
						}
					}
				})
			}
		}
	}
}

func TestLocalHostOwnershipUnknownStillRefuses(t *testing.T) {
	for _, machine := range []any{"local", nil} {
		t.Run(fmt.Sprint(machine), func(t *testing.T) {
			f := newFixture(t, options{})
			ctx := context.Background()
			h := &localHostTerms{}
			a := localHostAPI(f, h)
			op, err := a.OperateHost(ctx, "%1")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { op.End(); <-op.Done() }()
			// A saved launch without local launch data, or without known
			// machine ownership, cannot establish safe terminal access.
			hostOwnershipSession(t, f, 1, machine, "running", 4321, true)
			for name, read := range localHostReads(ctx) {
				if err := read(a); err == nil {
					t.Errorf("%s accepted unknown ownership", name)
				}
			}
			if err := op.Send(ctx, []control.HostKey{{Text: "must not be sent"}}); err == nil {
				t.Error("existing operation accepted unknown ownership")
			}
			if next, err := a.OperateHost(ctx, "%2"); err == nil || next != nil {
				if next != nil {
					next.End()
					<-next.Done()
				}
				t.Error("new operation accepted unknown ownership")
			}
			op.End()
			<-op.Done()
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.keys != 0 || len(h.owned) != 1 {
				t.Fatalf("unknown ownership reached provider: keys=%d, checks=%v", h.keys, h.owned)
			}
		})
	}
}
