package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// switchRunner is a runner that can end a session for a newer one, as
// SwitchAgent needs, and records the sessions it is asked to start.
type switchRunner struct {
	nopRunner
	st *store.Store

	mu       sync.Mutex
	launches []core.Launch
}

func (r *switchRunner) Start(_ context.Context, l core.Launch) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.launches = append(r.launches, l)
	return nil
}

func (r *switchRunner) Supersede(ctx context.Context, _ int64, end func(*store.Tx) error) error {
	return r.st.Update(ctx, end)
}

func (r *switchRunner) Retire(context.Context, int64) error { return nil }

func (r *switchRunner) started() []core.Launch {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]core.Launch(nil), r.launches...)
}

// switchCore is a core with two agents, fake and other, served on a socket
// in a new root; it returns the core, its runner, the server, the owner's
// client and the root.
func switchCore(t *testing.T) (*core.Core, *switchRunner, *Server, *Client, string) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "state"), 0o700)
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r := &switchRunner{st: st}
	c := &core.Core{
		People: people.New(nil, "owner", nil),
		Store:  st, Machine: &session.Machine{Store: st},
		Scopes:     map[string]core.Scope{"s": {Enabled: true, Owner: "chat"}},
		Workspaces: dirs{}, Runner: r, Agent: "fake",
		Agents: map[string]core.AgentDefaults{"fake": {}, "other": {}},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	srv := serve(t, root, c.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}))
	client, err := Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return c, r, srv, client, root
}

func switchEvent(t *testing.T, c *core.Core, sid int64, seq uint64, e agent.Event) {
	t.Helper()
	e.Seq = seq
	if err := c.Machine.Apply(context.Background(), sid, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
		t.Fatal(err)
	}
}

// runningThread starts a thread over the wire, on fake, and brings it to a
// running turn; it returns the thread and its session.
func runningThread(t *testing.T, c *core.Core, client *Client, key string) (control.ThreadID, int64) {
	t.Helper()
	ctx := context.Background()
	id, err := client.Start(ctx, control.StartRequest{Key: key, Scope: "s", Thread: key, Input: control.Input{Text: "Fix the build."}})
	if err != nil {
		t.Fatal(err)
	}
	var sid int64
	if err := c.Store.DB.QueryRow(`SELECT id FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1`, int64(id)).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	switchEvent(t, c, sid, 1, agent.Event{Kind: agent.SessionReady})
	if err := client.Send(ctx, id, key+"-first", control.Input{Text: "Fix the build."}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	switchEvent(t, c, sid, 2, agent.Event{Kind: agent.TurnStarted})
	return id, sid
}

// idleThread is runningThread whose turn gave its final reply and ended,
// and whose input the turn reported.
func idleThread(t *testing.T, c *core.Core, client *Client, key string) (control.ThreadID, int64) {
	t.Helper()
	id, sid := runningThread(t, c, client, key)
	switchEvent(t, c, sid, 3, agent.Event{Kind: agent.Text, Text: "The build passes now.", Final: true})
	switchEvent(t, c, sid, 4, agent.Event{Kind: agent.TurnEnded})
	if _, err := c.Store.DB.Exec(`DELETE FROM pending_inputs WHERE session_id = ?`, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.DB.Exec(`UPDATE sessions SET first_input='' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	return id, sid
}

// dump is every row a switch may change, to check that a refusal changed
// none of them.
func dump(t *testing.T, c *core.Core) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT id, thread_id, agent, state, launch, coalesce(first_input, '') FROM sessions ORDER BY id`,
		`SELECT id, state, kind FROM threads ORDER BY id`,
		`SELECT pos, kind, data FROM events ORDER BY pos`,
		`SELECT key FROM inbox WHERE key LIKE 'switch:%' ORDER BY key`,
	} {
		rows, err := c.Store.DB.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			v := make([]any, len(cols))
			p := make([]any, len(cols))
			for i := range v {
				p[i] = &v[i]
			}
			if err := rows.Scan(p...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, v...)
		}
		rows.Close()
	}
	return b.String()
}

// Over the wire, SwitchAgent of an idle worker thread starts a new session
// on the named agent in the thread's workspace, whose first input is the
// handoff the daemon composed; the same key switches once.
func TestSwitchAgentOverTheWire(t *testing.T) {
	c, r, _, client, _ := switchCore(t)
	ctx := context.Background()
	id, old := idleThread(t, c, client, "t1")
	var ws string
	if err := c.Store.DB.QueryRow(`SELECT workspace FROM threads WHERE id = ?`, int64(id)).Scan(&ws); err != nil || ws == "" {
		t.Fatalf("workspace %q: %v", ws, err)
	}
	want, err := handoff.Compose(ctx, c.Store.DB, id, handoff.Facts{Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Fix the build.", "The build passes now.", "Branch: main"} {
		if !strings.Contains(want, part) {
			t.Fatalf("the handoff has no %q:\n%s", part, want)
		}
	}
	launched := len(r.started())

	sid, err := client.SwitchAgent(ctx, control.SwitchAgentRequest{ID: id, Key: "switch-1", Agent: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if sid == 0 || sid == old {
		t.Fatalf("new session %d, old %d", sid, old)
	}
	var (
		thread      int64
		ag, state   string
		firstInput  []byte
		threadState string
	)
	if err := c.Store.DB.QueryRow(`SELECT thread_id, agent, state, first_input FROM sessions WHERE id = ?`, sid).
		Scan(&thread, &ag, &state, &firstInput); err != nil {
		t.Fatal(err)
	}
	if control.ThreadID(thread) != id || ag != "other" || control.State(state) != control.Creating {
		t.Fatalf("new session: thread %d agent %q state %s", thread, ag, state)
	}
	var first core.FirstInput
	if err := json.Unmarshal(firstInput, &first); err != nil {
		t.Fatal(err)
	}
	if first.Text != want || first.Dir != ws || first.PreviousSession != old {
		t.Fatalf("first input: text %q dir %q previous %d", first.Text, first.Dir, first.PreviousSession)
	}
	if err := c.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id = ?`, old).Scan(&state); err != nil || control.State(state) != control.Closed {
		t.Fatalf("old session %s: %v", state, err)
	}
	var after string
	if err := c.Store.DB.QueryRow(`SELECT workspace, state FROM threads WHERE id = ?`, int64(id)).Scan(&after, &threadState); err != nil {
		t.Fatal(err)
	}
	if after != ws || control.State(threadState) != control.Creating {
		t.Fatalf("thread workspace %q state %s", after, threadState)
	}
	ls := r.started()
	if len(ls) != launched+1 {
		t.Fatalf("launches: %d, want %d", len(ls), launched+1)
	}
	l := ls[len(ls)-1]
	if l.Session != sid || l.Thread != id || l.Agent != "other" || l.Dir != ws || l.Input.Text != want {
		t.Fatalf("launch: session %d thread %d agent %q dir %q text %q", l.Session, l.Thread, l.Agent, l.Dir, l.Input.Text)
	}

	before := dump(t, c)
	again, err := client.SwitchAgent(ctx, control.SwitchAgentRequest{ID: id, Key: "switch-1", Agent: "other"})
	if err != nil || again != sid {
		t.Fatalf("repeat: %d %v", again, err)
	}
	if dump(t, c) != before || len(r.started()) != launched+1 {
		t.Fatal("a repeated key switched again")
	}
}

// Over the wire, each refusal is an error the caller can tell, and none of
// them changes the thread.
func TestSwitchAgentRefusalsOverTheWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		// prepare makes the thread to switch, and the client that asks.
		prepare func(t *testing.T, c *core.Core, srv *Server, client *Client, root string) (control.ThreadID, *Client)
		agent   string
		check   func(error) bool
	}{
		{
			name: "running turn",
			prepare: func(t *testing.T, c *core.Core, _ *Server, client *Client, _ string) (control.ThreadID, *Client) {
				id, _ := runningThread(t, c, client, "t")
				return id, client
			},
			agent: "other",
			check: func(err error) bool { return errors.Is(err, core.ErrBusy) },
		},
		{
			name: "unknown agent",
			prepare: func(t *testing.T, c *core.Core, _ *Server, client *Client, _ string) (control.ThreadID, *Client) {
				id, _ := idleThread(t, c, client, "t")
				return id, client
			},
			agent: "nope",
			check: func(err error) bool {
				return err != nil && strings.Contains(err.Error(), control.ErrUnknownAgent.Error())
			},
		},
		{
			name: "current agent",
			prepare: func(t *testing.T, c *core.Core, _ *Server, client *Client, _ string) (control.ThreadID, *Client) {
				id, _ := idleThread(t, c, client, "t")
				return id, client
			},
			agent: "fake",
			check: func(err error) bool { return errors.Is(err, session.ErrRefused) },
		},
		{
			name: "supervisor thread",
			prepare: func(t *testing.T, c *core.Core, _ *Server, client *Client, _ string) (control.ThreadID, *Client) {
				id, _ := idleThread(t, c, client, "t")
				// No operation starts a supervisor's thread on the owner's
				// connection; the store marks this one so.
				if _, err := c.Store.DB.Exec(`UPDATE threads SET kind = ? WHERE id = ?`, string(control.KindSupervisor), int64(id)); err != nil {
					t.Fatal(err)
				}
				return id, client
			},
			agent: "other",
			check: func(err error) bool { return errors.Is(err, session.ErrRefused) },
		},
		{
			name: "caller Start refuses",
			prepare: func(t *testing.T, c *core.Core, srv *Server, client *Client, root string) (control.ThreadID, *Client) {
				id, _ := idleThread(t, c, client, "t")
				token, err := srv.Issue(c.As(control.Caller{Principal: "owner", Scopes: []string{"s"},
					May: control.OpRead | control.OpSend | control.OpAnswer | control.OpStop}))
				if err != nil {
					t.Fatal(err)
				}
				other, err := DialToken(root, token)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { other.Close() })
				return id, other
			},
			agent: "other",
			check: func(err error) bool { return errors.Is(err, core.ErrForbidden) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r, srv, client, root := switchCore(t)
			id, caller := tc.prepare(t, c, srv, client, root)
			before, launched := dump(t, c), len(r.started())
			sid, err := caller.SwitchAgent(context.Background(), control.SwitchAgentRequest{ID: id, Key: "switch", Agent: tc.agent})
			if !tc.check(err) || sid != 0 {
				t.Fatalf("switch: %d %v", sid, err)
			}
			if after := dump(t, c); after != before {
				t.Fatalf("the refusal changed the store:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			if len(r.started()) != launched {
				t.Fatal("the refusal launched a session")
			}
		})
	}
}

// Daemons through main's 4.16 do not have the SwitchAgent operation.
func TestSwitchAgentNeverSendsBefore417(t *testing.T) {
	for _, version := range []string{"4.15", "4.16"} {
		t.Run(version, func(t *testing.T) {
			var written bytes.Buffer
			c := &Client{daemon: version, peer: newPeer(&written, nil)}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err := c.SwitchAgent(ctx, control.SwitchAgentRequest{ID: 7, Key: "switch", Agent: "other"})
			if err == nil || !strings.Contains(err.Error(), "4.17") || written.Len() != 0 {
				t.Fatalf("SwitchAgent sent to a %s daemon or hid the version requirement: %v, wrote %q", version, err, written.String())
			}
		})
	}
}
