package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// mismatchFixture is a store whose scope c1 has supervisor thread 1, in
// state, with one session of agent running, and a core that starts
// threads on the fake runner.
type mismatchFixture struct {
	root   string
	st     *store.Store
	c      *core.Core
	w      *fileWorker
	log    bytes.Buffer
	notice []string // the owner's notices, once per key as TellOwner posts them
}

func newMismatchFixture(t *testing.T, state control.State, running string) *mismatchFixture {
	t.Helper()
	f := &mismatchFixture{root: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(f.root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.st = st
	m := &session.Machine{Store: st}
	f.w = &fileWorker{m: m}
	f.c = &core.Core{Store: st, Machine: m, Runner: f.w, Log: slog.New(slog.DiscardHandler), Agent: "fake",
		Agents: map[string]core.AgentDefaults{"fake": {}, "other": {}}, People: people.New(nil, "owner", nil),
		Scopes: map[string]core.Scope{"c1": {Enabled: true, Owner: "chat"}}, Owners: map[string]control.ScopeOwner{"chat": &fileOwner{}},
		Workspaces: confinedWorkspace{}}
	exec(t, f.c, `INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
		VALUES (1, 'c1', 'hataori-supervisor', 'owner', '`+string(state)+`', 1, 'supervisor', '`+filepath.Join(f.root, "confined", "c1")+`', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, '`+running+`', 'idle', 0, 0)`)
	return f
}

// confinedWorkspace gives a confined thread the directory it is asked for.
type confinedWorkspace struct{ core.Workspaces }

func (confinedWorkspace) Confined(_ context.Context, _ control.ThreadID, dir string) (string, error) {
	return dir, nil
}

// sessions is a daemon's Sessions on f's store, with scope c1's
// supervisor sv; its Tell keeps each key once in the store, as the chat
// front end's TellOwner does.
func (f *mismatchFixture) sessions(sv Scope) *Sessions {
	return &Sessions{Core: f.c, Tokens: &recordingTokens{}, Root: f.root, Hataori: "hataori", Owner: "owner",
		Scopes: map[string]Scope{"c1": sv}, Log: slog.New(slog.NewTextHandler(&f.log, nil)),
		Tell: func(ctx context.Context, key, text string) error {
			res, err := f.st.DB.ExecContext(ctx, `INSERT INTO chat_notices (client, channel, message, received_at)
				VALUES ('chat', 'owner', ?, 0) ON CONFLICT DO NOTHING`, "owner:"+key)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				f.notice = append(f.notice, text)
			}
			return nil
		}}
}

func (f *mismatchFixture) errorLines() int {
	return strings.Count(f.log.String(), "level=ERROR")
}

// A live supervisor thread on another agent than the config names gets the
// owner exactly one notice naming the scope and the fix, and one ERROR
// line; a second start of the daemon on the same store tells nothing more,
// and the thread is kept.
func TestSupervisorAgentMismatchTellsTheOwnerOnce(t *testing.T) {
	ctx := context.Background()
	f := newMismatchFixture(t, control.Idle, "fake")
	if id, err := f.sessions(Scope{Agent: "other"}).StartOne(ctx, "c1"); err != nil || id != 1 {
		t.Fatalf("started %d, %v; want the live thread 1", id, err)
	}
	if len(f.notice) != 1 {
		t.Fatalf("the owner got %d notices, want 1: %q", len(f.notice), f.notice)
	}
	for _, want := range []string{"scope c1", "other", "fake", "Close the old supervisor thread"} {
		if !strings.Contains(f.notice[0], want) {
			t.Errorf("notice %q does not say %q", f.notice[0], want)
		}
	}
	if n := f.errorLines(); n != 1 {
		t.Errorf("%d ERROR lines, want 1:\n%s", n, f.log.String())
	}
	if !strings.Contains(f.log.String(), "scope=c1") || !strings.Contains(f.log.String(), "configured=other") {
		t.Errorf("the ERROR line does not name the scope and the configured agent:\n%s", f.log.String())
	}
	// The daemon's next start: a new Sessions on the same store.
	if id, err := f.sessions(Scope{Agent: "other"}).StartOne(ctx, "c1"); err != nil || id != 1 {
		t.Fatalf("started %d, %v again; want the live thread 1", id, err)
	}
	if len(f.notice) != 1 {
		t.Errorf("the owner got %d notices after a second start, want still 1", len(f.notice))
	}
	if len(f.w.starts) != 0 {
		t.Errorf("%d threads started, want the live one kept", len(f.w.starts))
	}
}

// A thread on the configured agent, named or the instance default, and one
// that the configured fallback put on its agent tell nobody; one on the
// fallback's agent that the fallback did not choose does.
func TestSupervisorAgentMatchTellsNobody(t *testing.T) {
	onFallback := func(role fallbackRole) func(*testing.T, *mismatchFixture) {
		return func(t *testing.T, f *mismatchFixture) {
			raw, err := json.Marshal(fallbackRuntime{State: fallbackSelectionState{Thread: 1, Directory: filepath.Join(f.root, "confined", "c1"), Role: role},
				Session: 1, MainSession: 1})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.st.DB.Exec(`INSERT INTO supervisor_fallbacks(scope,thread,state) VALUES('c1',1,?)`, string(raw)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name    string
		sv      Scope
		running string
		put     func(*testing.T, *mismatchFixture)
		told    int
	}{
		{name: "named", sv: Scope{Agent: "other"}, running: "other"},
		{name: "instance default", sv: Scope{}, running: "fake"},
		{name: "on the fallback", sv: Scope{Agent: "other", Fallback: &instance.SupervisorFallback{Agent: "fake"}}, running: "fake",
			put: onFallback(fallbackRoleFallback)},
		{name: "fallback's agent, not chosen by it", sv: Scope{Agent: "other", Fallback: &instance.SupervisorFallback{Agent: "fake"}}, running: "fake",
			put: onFallback(fallbackRoleMain), told: 1},
		{name: "fallback's agent, no selection", sv: Scope{Agent: "other", Fallback: &instance.SupervisorFallback{Agent: "fake"}}, running: "fake", told: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMismatchFixture(t, control.Idle, tc.running)
			if tc.put != nil {
				tc.put(t, f)
			}
			if id, err := f.sessions(tc.sv).StartOne(context.Background(), "c1"); err != nil || id != 1 {
				t.Fatalf("started %d, %v; want the live thread 1", id, err)
			}
			if len(f.notice) != tc.told || f.errorLines() != tc.told {
				t.Errorf("%d notices and %d ERROR lines, want %d of each:\n%s", len(f.notice), f.errorLines(), tc.told, f.log.String())
			}
		})
	}
}

// With the old thread closed, nobody is told, and a new supervisor thread
// starts on the configured agent.
func TestSupervisorAgentMismatchClosedThreadStartsAnew(t *testing.T) {
	f := newMismatchFixture(t, control.Closed, "fake")
	id, err := f.sessions(Scope{Agent: "other"}).StartOne(context.Background(), "c1")
	if err != nil || id == 0 || id == 1 {
		t.Fatalf("started %d, %v; want a new thread", id, err)
	}
	if len(f.notice) != 0 || f.errorLines() != 0 {
		t.Errorf("%d notices and %d ERROR lines, want none:\n%s", len(f.notice), f.errorLines(), f.log.String())
	}
	if len(f.w.starts) != 1 || f.w.starts[0].Agent != "other" {
		t.Fatalf("launches %+v, want one of agent other", f.w.starts)
	}
	var agent string
	if err := f.st.DB.QueryRow(`SELECT agent FROM sessions WHERE thread_id = ?`, int64(id)).Scan(&agent); err != nil || agent != "other" {
		t.Errorf("the new thread's session runs %q, %v; want other", agent, err)
	}
}
