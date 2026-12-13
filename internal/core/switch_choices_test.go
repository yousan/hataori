package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

func choiceOwner() control.Caller {
	return control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
}

// choiceRows includes every table, including inputs, approvals and notification
// queues, rather than only the rows the switch implementation usually writes.
func choiceRows(t *testing.T, f *fixture) string {
	t.Helper()
	rows, err := f.core.Store.DB.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	var out strings.Builder
	for _, name := range tables {
		rows, err := f.core.Store.DB.Query(`SELECT * FROM "` + strings.ReplaceAll(name, `"`, `""`) + `" ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&out, name)
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values, ptrs := make([]any, len(cols)), make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%#v\n", values)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return out.String()
}

func choiceFiles(t *testing.T, root string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(&out, path, info.Mode())
		if !d.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&out, "%q\n", data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// checkChoiceRead verifies both successful and refused queries are read-only.
func checkChoiceRead(t *testing.T, f *fixture, query func() ([]string, error), want []string, wantErr error) {
	t.Helper()
	workspace := t.TempDir()
	if err := os.Mkdir(filepath.Join(workspace, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "nested", "work"), []byte("only copy of unfinished work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Missing-workspace cases retain their invalid path; all other fixtures use
	// this real private directory so an accidental write is observable.
	if _, err := f.core.Store.DB.Exec(`UPDATE threads SET workspace = ? WHERE workspace IS NOT NULL AND workspace != ''`, workspace); err != nil {
		t.Fatal(err)
	}
	before, files, calls := choiceRows(t, f), choiceFiles(t, workspace), f.runner.Calls()
	var told string
	if p := f.core.Subscriptions; p != nil {
		told = fmt.Sprint(p.told)
	}
	got, err := query()
	if wantErr != nil {
		if !errors.Is(err, wantErr) || got != nil {
			t.Errorf("choices = %v, %v; want nil, %v", got, err, wantErr)
		}
	} else if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %#v, %v; want %#v", got, err, want)
	}
	if after := choiceRows(t, f); before != after {
		t.Error("query changed persistent state")
	}
	if choiceFiles(t, workspace) != files {
		t.Error("query changed workspace contents")
	}
	if f.runner.Calls() != calls {
		t.Errorf("query called runner: before %q, after %q", calls, f.runner.Calls())
	}
	if p := f.core.Subscriptions; p != nil && told != fmt.Sprint(p.told) {
		t.Error("query changed subscription notification state")
	}
}

func TestSwitchChoicesFilters(t *testing.T) {
	for _, tc := range []struct {
		name    string
		machine any
		set     func(*testing.T, *fixture, control.ThreadID)
		want    []string
	}{
		{name: "sorted registered alternatives", want: []string{"alpha", "other", "zeta"}},
		{name: "local offerings", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			f.core.LocalAgents = []string{"zeta", "fake", "zeta", "unregistered"}
		}, want: []string{"zeta"}},
		{name: "empty local offerings", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			f.core.LocalAgents = []string{}
		}, want: []string{}},
		{name: "placed local offerings", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			f.core.LocalAgents = []string{"other"} // Placement's entry is authoritative.
			f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {Agents: []string{"alpha", "fake"}}}}
		}, want: []string{"alpha"}},
		{name: "remote offerings", machine: "remote", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{
				"local": {Agents: []string{"alpha"}}, "remote": {Agents: []string{"other", "other", "unregistered"}},
			}}
			sc := f.core.Scopes["s"]
			sc.Machines = []string{"remote"}
			f.core.Scopes["s"] = sc
		}, want: []string{"other"}},
		{name: "nil remote offerings permit registered agents", machine: "remote", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"remote": {}}}
		}, want: []string{"alpha", "other", "zeta"}},
		{name: "no settings capability", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET no_project_settings = 1 WHERE id = ?`, id)
			f.core.CanOmitProjectSettings = func(name string) bool { return name == "other" }
		}, want: []string{"other"}},
		{name: "no settings capability reader", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET no_project_settings = 1 WHERE id = ?`, id)
		}, want: []string{}},
		{name: "single legacy agent", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			f.core.Agents = nil
		}, want: []string{}},
		{name: "newest session supplies current agent", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `INSERT INTO sessions (thread_id, agent, state, created_at, updated_at) VALUES (?, 'other', 'idle', 1, 1)`, id)
		}, want: []string{"alpha", "fake", "zeta"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id := choiceFixture(t, tc.machine)
			f.core.Agents["zeta"], f.core.Agents["alpha"], f.core.Agents[""] = AgentDefaults{}, AgentDefaults{}, AgentDefaults{}
			if tc.set != nil {
				tc.set(t, f, id)
			}
			checkChoiceRead(t, f, func() ([]string, error) {
				return f.core.SwitchChoices(context.Background(), choiceOwner(), id)
			}, tc.want, nil)
		})
	}
}

// Seed the machine at creation: a placed thread cannot move to another one.
// These fixtures need no actual placement, connection or adapter launch.
func choiceFixture(t *testing.T, machine any) (*fixture, control.ThreadID) {
	t.Helper()
	f := switchFixture(t)
	if machine == nil {
		machine = "local"
	}
	if name, ok := machine.(string); ok && name != "local" {
		choiceExec(t, f, `INSERT INTO machines (key, configured) VALUES (?, 1)`, name)
	}
	choiceExec(t, f, `INSERT INTO threads (id, scope, key, started_by, state, workspace, machine, created_at, updated_at) VALUES (1, 's', 't', 'owner', 'idle', 'workspace', ?, 1, 1)`, machine)
	choiceExec(t, f, `INSERT INTO sessions (thread_id, agent, state, created_at, updated_at) VALUES (1, 'fake', 'idle', 1, 1)`)
	return f, 1
}

func choiceExec(t *testing.T, f *fixture, query string, args ...any) {
	t.Helper()
	if _, err := f.core.Store.DB.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchChoicesRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		machine any
		set     func(*testing.T, *fixture, control.ThreadID)
		caller  *control.Caller
		want    error
	}{
		{name: "guest", caller: &control.Caller{Scopes: []string{"s"}, May: all}, want: ErrForbidden},
		{name: "allowed member is not owner", caller: &control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all}, want: ErrForbidden},
		{name: "unresolved identity cannot claim owner", caller: &control.Caller{From: "chat:unknown", Principal: "owner", Scopes: []string{"s"}, May: all}, want: ErrForbidden},
		{name: "no start grant", caller: &control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead}, want: ErrForbidden},
		{name: "hidden scope", caller: &control.Caller{Principal: "owner", Scopes: []string{"elsewhere"}, May: all}, want: ErrNotFound},
		{name: "proposal caller", caller: &control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, Propose: true}, want: ErrForbidden},
		{name: "disabled scope", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			sc := f.core.Scopes["s"]
			sc.Enabled = false
			f.core.Scopes["s"] = sc
		}, want: ErrDisabled},
		{name: "removed scope", set: func(t *testing.T, f *fixture, _ control.ThreadID) { delete(f.core.Scopes, "s") }, want: ErrDisabled},
		{name: "supervisor", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET kind = 'supervisor' WHERE id = ?`, id)
		}, want: session.ErrRefused},
		{name: "conversation", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET kind = 'conversation' WHERE id = ?`, id)
		}, want: session.ErrRefused},
		{name: "confined", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET confined = 1 WHERE id = ?`, id)
		}, want: session.ErrRefused},
		{name: "taken in", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET foreign_workspace = 1 WHERE id = ?`, id)
		}, want: session.ErrRefused},
		{name: "empty workspace", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET workspace = '' WHERE id = ?`, id)
		}, want: session.ErrRefused},
		{name: "null machine", machine: sql.NullString{}, want: session.ErrRefused},
		{name: "empty machine", machine: "", want: session.ErrRefused},
		{name: "unknown machine without placement", machine: "missing", want: session.ErrRefused},
		{name: "unknown placed machine", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{}}
		}, want: session.ErrRefused},
		{name: "scope machine policy", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}}}
			sc := f.core.Scopes["s"]
			sc.Machines = []string{"remote"}
			f.core.Scopes["s"] = sc
		}, want: session.ErrRefused},
		{name: "scope forbids local without placement", set: func(t *testing.T, f *fixture, _ control.ThreadID) {
			sc := f.core.Scopes["s"]
			sc.Machines = []string{}
			f.core.Scopes["s"] = sc
		}, want: session.ErrRefused},
		{name: "unknown current agent", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE sessions SET agent = 'removed' WHERE thread_id = ?`, id)
		}, want: control.ErrUnknownAgent},
		{name: "missing agents", set: func(t *testing.T, f *fixture, _ control.ThreadID) { f.core.Agents = map[string]AgentDefaults{} }, want: control.ErrUnknownAgent},
		{name: "missing legacy configuration", set: func(t *testing.T, f *fixture, _ control.ThreadID) { f.core.Agents, f.core.Agent = nil, "" }, want: control.ErrUnknownAgent},
		{name: "closed session", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE sessions SET state = 'closed' WHERE thread_id = ?`, id)
		}, want: ErrClosed},
		{name: "removed workspace retains its recorded path", set: func(t *testing.T, f *fixture, id control.ThreadID) {
			choiceExec(t, f, `UPDATE threads SET state = 'removed', trash = 'trash/workspace' WHERE id = ?`, id)
			choiceExec(t, f, `UPDATE sessions SET state = 'removed' WHERE thread_id = ?`, id)
		}, want: ErrClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id := choiceFixture(t, tc.machine)
			subscriptionPeople(f)
			if tc.set != nil {
				tc.set(t, f, id)
			}
			caller := choiceOwner()
			if tc.caller != nil {
				caller = *tc.caller
			}
			checkChoiceRead(t, f, func() ([]string, error) {
				return f.core.SwitchChoices(context.Background(), caller, id)
			}, nil, tc.want)
		})
	}
}

func TestSwitchChoicesDuringRunningTurn(t *testing.T) {
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnStarted})
	checkChoiceRead(t, f, func() ([]string, error) {
		return f.core.SwitchChoices(context.Background(), choiceOwner(), id)
	}, []string{"other"}, nil)
	if _, err := f.switchAgent(id, "busy", "other", "go"); !errors.Is(err, ErrBusy) {
		t.Fatalf("actual switch during running turn: %v", err)
	}
}

func TestSwitchChoicesApprovalDestinationsWithoutNotifications(t *testing.T) {
	for _, machine := range []string{"local", "remote"} {
		t.Run(machine, func(t *testing.T) {
			f, id := choiceFixture(t, machine)
			subscriptionPeople(f)
			f.core.Agents["denied"] = AgentDefaults{}
			f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{machine: {}}}
			f.core.Subscriptions = &Subscriptions{
				Probe: func(_ context.Context, account LoginAccount) bool {
					return account.Machine == machine && account.Agent == "other" && account.ConfigDir == ""
				},
				Refused: func(context.Context, string, string) { t.Error("query published a subscription refusal") },
			}
			// The public boundary is owner-only, so ordinary owner calls are
			// subscription-exempt. Exercise the existing approval narrowing on
			// the private API, as used by approved Start/switch calls.
			a := f.core.As(choiceOwner()).(*api)
			approver := control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all}
			a.approver = &approver
			checkChoiceRead(t, f, func() ([]string, error) {
				return a.switchChoices(context.Background(), id)
			}, []string{"other"}, nil)
			// Owner exemption remains the same as Start, regardless of billing.
			checkChoiceRead(t, f, func() ([]string, error) {
				return f.core.SwitchChoices(context.Background(), choiceOwner(), id)
			}, []string{"denied", "other"}, nil)
			f.core.Subscriptions.Probe = nil
			checkChoiceRead(t, f, func() ([]string, error) {
				return a.switchChoices(context.Background(), id)
			}, []string{}, nil)
		})
	}
}

func TestSwitchChoicesReadFailures(t *testing.T) {
	f := switchFixture(t)
	id, _ := f.idle(t, "t")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := f.core.SwitchChoices(ctx, choiceOwner(), id); err == nil || got != nil {
		t.Fatalf("cancelled read: %v, %v", got, err)
	}
	if got, err := f.core.SwitchChoices(context.Background(), choiceOwner(), id+1); !errors.Is(err, ErrNotFound) || got != nil {
		t.Fatalf("missing thread: %v, %v", got, err)
	}
	// An orphaned thread is corrupt persisted state, never an empty list.
	choiceExec(t, f, `INSERT INTO threads (scope, key, started_by, state, created_at, updated_at) VALUES ('s', 'orphan', 'owner', 'idle', 1, 1)`)
	checkChoiceRead(t, f, func() ([]string, error) {
		return f.core.SwitchChoices(context.Background(), choiceOwner(), id+1)
	}, nil, sql.ErrNoRows)
}
