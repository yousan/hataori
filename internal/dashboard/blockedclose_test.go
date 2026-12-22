package dashboard

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	hsession "github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Only external I/O is fake: close callbacks and state changes run through
// the same SQLite transaction and session machine as the real runner.
type blockedRunner struct {
	core.Runner
	machine  *hsession.Machine
	launches []core.Launch
	stopped  []int64
}

func (r *blockedRunner) Device(context.Context, int64) string { return "" }

func (r *blockedRunner) Start(_ context.Context, l core.Launch) error {
	r.launches = append(r.launches, l)
	return nil
}
func (r *blockedRunner) Shut(ctx context.Context, sid int64, reason string, also ...func(*store.Tx) error) error {
	err := r.machine.Store.Update(ctx, func(tx *store.Tx) error {
		for _, f := range also {
			if err := f(tx); err != nil {
				return err
			}
		}
		return r.machine.ApplyTx(ctx, tx, sid, hsession.Input{Kind: hsession.Close, Reason: reason})
	})
	if err == nil {
		r.stopped = append(r.stopped, sid)
	}
	return err
}

type blockedWorkspaces struct{ core.Workspaces }

func (blockedWorkspaces) Make(context.Context, control.ThreadID, string, func(core.Placement) error) (string, error) {
	return "workspace", nil
}
func (blockedWorkspaces) Adopt(context.Context, control.ThreadID, core.Placement) (string, bool, error) {
	return "", false, nil
}

type blockedOwner struct{}

func (blockedOwner) NewThread(context.Context, string, string, string) (control.LinkRef, bool, error) {
	return control.LinkRef{Client: "fake", Channel: "s", Thread: "t"}, true, nil
}

// Thread returns A's real detail, then retries it before the handler can
// close. Promoting the guarded capability keeps the wrapper transparent.
type retryAfterBlockedRead struct {
	control.API
	control.BlockedStartCloser
	after func() error
}

func (a *retryAfterBlockedRead) Thread(ctx context.Context, id control.ThreadID, before, limit int) (control.ThreadDetail, error) {
	d, err := a.API.Thread(ctx, id, before, limit)
	if err == nil && a.after != nil {
		f := a.after
		a.after = nil
		err = f()
	}
	return d, err
}

func TestBlockedCloseChoiceCannotCloseReplacement(t *testing.T) {
	for _, capability := range []bool{true, false} {
		for _, state := range []control.State{control.Failed, control.Idle} {
			t.Run(fmt.Sprintf("%s/capability=%v", state, capability), func(t *testing.T) {
				ctx := context.Background()
				root := t.TempDir()
				if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
					t.Fatal(err)
				}
				st, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { st.Close() })
				m := &hsession.Machine{Store: st}
				r := &blockedRunner{machine: m}
				c := &core.Core{Store: st, Machine: m, Runner: r, Workspaces: blockedWorkspaces{}, Agent: "fake", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), People: people.New(nil, "owner", nil), Scopes: map[string]core.Scope{"s": {Enabled: true, Owner: "fake"}}, Owners: map[string]control.ScopeOwner{"fake": blockedOwner{}}}
				a := c.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpStart | control.OpClose, Via: "dashboard"})
				id, err := a.Start(ctx, control.StartRequest{Key: "t", Scope: "s", Thread: "t", Repo: "https://example.com/r.git", Input: control.Input{Text: "go"}})
				if err != nil {
					t.Fatal(err)
				}
				old := r.launches[0].Session
				if err = m.Apply(ctx, old, hsession.Input{Kind: hsession.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: []string{".agent/settings.json"}}}); err != nil {
					t.Fatal(err)
				}
				var replacement int64
				var events int
				wrapped := &retryAfterBlockedRead{API: a, BlockedStartCloser: a.(control.BlockedStartCloser), after: func() error {
					if err := a.StartWithoutSettings(ctx, id, old); err != nil {
						return err
					}
					replacement = r.launches[1].Session
					input := hsession.Input{Kind: hsession.StartTimeout}
					if state == control.Idle {
						input = hsession.Input{Kind: hsession.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}
					}
					if err := m.Apply(ctx, replacement, input); err != nil {
						return err
					}
					if err := st.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&events); err != nil {
						return err
					}
					return nil
				}}
				var exposed control.API = wrapped
				if !capability {
					exposed = noAPI{wrapped}
				}
				s := start(t, Config{}, func(s *Server) { s.For = only(exposed) })
				token := signIn(t, s)
				hr := requestTo(t, first(s), http.MethodPost, ChoosePath, strings.NewReader(fmt.Sprintf(`{"thread":%d,"session":%d,"choice":"closed"}`, id, old)))
				hr.Header.Set("Authorization", "Bearer "+token)
				hr.Header.Set("Origin", first(s).base.String())
				hr.Header.Set("Content-Type", "application/json")
				resp, err := client(first(s)).Do(hr)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				d, err := a.Thread(ctx, id, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				var after int
				if err := st.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&after); err != nil {
					t.Fatal(err)
				}
				if replacement == 0 || resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), notBlocked) || d.State != state || len(r.stopped) != 0 || after != events {
					t.Fatalf("A=%d B=%d: HTTP %d %s; state=%s stops=%v events=%d -> %d", old, replacement, resp.StatusCode, body, d.State, r.stopped, events, after)
				}
			})
		}
	}
}
