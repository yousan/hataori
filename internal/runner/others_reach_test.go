package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/store"
)

var errStopped = errors.New("fixture: stopped before the session host")

// recordLaunch records what an adapter's Launch returns and stops the
// launch there, before any file is written or host started.
type recordLaunch struct {
	agent.Adapter
	got agent.Launch
}

func (a *recordLaunch) CanOmitProjectSettings() bool { return agent.CanOmitProjectSettings(a.Adapter) }

func (a *recordLaunch) Launch(s agent.Spec) (agent.Launch, error) {
	l, err := a.Adapter.Launch(s)
	if err != nil {
		return l, err
	}
	a.got = l
	return agent.Launch{}, errStopped
}

// A session of a scope that people other than the owner reach runs without
// the workspace's own settings, which could choose another login than the
// shared one that let them in (#2046): Claude Code is launched with
// --setting-sources user, a resumed session too. A scope only the owner
// reaches keeps them.
func TestOthersReachLaunchesWithUserSettingsOnly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 'shared', 'one', 'owner', 'creating', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'claude-code', 'creating', 0, 0)`,
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (2, 'own', 'two', 'owner', 'creating', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (2, 2, 'claude-code', 'creating', 0, 0)`,
	} {
		if _, err := st.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	cc, err := claudecode.New([]byte(`{"command": "claude"}`))
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Store: st, Root: root, OthersReach: func(scope string) bool { return scope == "shared" }}
	for _, tc := range []struct {
		session int64
		want    bool
	}{{1, true}, {2, false}} {
		for _, resume := range []string{"", "00000000-0000-4000-8000-000000000001"} {
			a := &recordLaunch{Adapter: cc}
			_, err := r.launch(ctx, tc.session, "claude-code", a, agent.Spec{Dir: t.TempDir(), StateDir: t.TempDir(), ResumeID: resume}, firstInput{})
			if !errors.Is(err, errStopped) {
				t.Fatalf("session %d: launch: %v", tc.session, err)
			}
			i := slices.Index(a.got.Argv, "--setting-sources")
			user := i >= 0 && i+1 < len(a.got.Argv) && a.got.Argv[i+1] == "user"
			if user != tc.want || a.got.NoProjectSettings != tc.want {
				t.Fatalf("session %d, resume %q: argv %q, NoProjectSettings %v; want user settings only: %v", tc.session, resume, a.got.Argv, a.got.NoProjectSettings, tc.want)
			}
		}
	}
	// An agent that cannot leave them out is not refused for it.
	if !r.othersReach("shared", &researchUnattested{}) || r.othersReach("shared", &recordLaunch{}) || r.othersReach("own", &researchUnattested{}) {
		t.Fatal("othersReach does not follow the agent's capability")
	}
}
