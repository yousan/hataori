package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

// Establish an ordinary busy worker through the real core lifecycle with the
// record-only runner/workspace maker. Unlike the older deferred fixture, this
// never manufactures a row in the legacy workspaces table. No process starts.
func establishedDeferredMetadata(t *testing.T) *deferredFixture {
	t.Helper()
	f := newFixture(t, fakeOwner{key: "established"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	target, sid := f.running(t, "established")
	for _, q := range []string{
		`DELETE FROM pending_inputs`, // retire only the record-only initial input
		`UPDATE sessions SET first_input='',agent_session_id='original-conversation'`,
		`UPDATE threads SET repo='repo'`,
		`INSERT INTO threads(id,scope,key,started_by,state,confined,kind,created_at,updated_at) VALUES(10,'s','supervisor','owner','running',1,'supervisor',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,agent_session_id,state,created_at,updated_at) VALUES(10,10,'fake','source-conversation','running',0,0)`,
	} {
		if _, e := f.core.Store.DB.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	x := &deferredFixture{fixture: f, target: target, sid: sid, repos: []string{"repo"}, caller: control.Caller{From: "supervisor:s", AsksIn: 10, Scopes: []string{"s"}, May: control.OpRead | control.OpSend, RefuseBusy: true, OrdinaryOnly: true, Mark: "supervisor", DeferInput: true}}
	x.reconstruct()
	return x
}

func TestDeferredEstablishedWorkerMetadata(t *testing.T) {
	ctx := context.Background()
	x := establishedDeferredMetadata(t)
	if n := count(t, x.core.Store, "workspaces"); n != 0 {
		t.Fatal("normal launch unexpectedly needed a legacy workspace row", n)
	}
	if dir, e := x.core.WorkspaceDir(ctx, x.target); e != nil || dir != "dir" {
		t.Fatal("normal launch lost its canonical workspace", dir, e)
	}
	if sid, state, e := x.core.current(ctx, x.core.Store.DB, x.target); e != nil || sid != x.sid || state != control.Running {
		t.Fatal("fixture is not an established busy worker", sid, state, e)
	}
	var source int64
	if e := x.core.Store.DB.QueryRow(`SELECT id FROM sessions WHERE thread_id=10`).Scan(&source); e != nil || source != 10 {
		t.Fatal("source session is present for this reproduction", source, e)
	}
	// Pin the precise incompatible lookup, independently of the API assertion:
	// both sessions and the canonical directory exist, but this join has no row.
	var legacy int64
	if e := x.core.Store.DB.QueryRow(`SELECT w.id FROM threads t JOIN workspaces w ON w.thread_id=t.id JOIN sessions s ON s.id=? WHERE t.id=?`, x.sid, x.target).Scan(&legacy); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("fixture did not isolate the legacy inner join", e)
	}
	before := x.runner.Calls()
	r := x.queue(t)
	if r.Number <= 0 || r.State != "queued" || r.Session != x.sid {
		t.Fatal("established busy worker needs a durable queued receipt", r)
	}
	var raw string
	if e := x.core.Store.DB.QueryRow(`SELECT data FROM deferred_sends WHERE id=?`, r.Number).Scan(&raw); e != nil {
		t.Fatal(e)
	}
	var payload map[string]any
	if e := json.Unmarshal([]byte(raw), &payload); e != nil || payload["WorkspaceDir"] != "dir" || payload["Workspace"] != float64(0) {
		t.Fatal("canonical workspace was not captured independently of legacy rows", payload, e)
	}
	// Reopen the isolated store: the receipt and exact retry identity must not
	// depend on an in-memory queue, and neither queue nor retry is delivery.
	if e := x.core.Store.Close(); e != nil {
		t.Fatal(e)
	}
	st, e := store.Open(ctx, x.root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { st.Close() })
	x.core.Store, x.core.Machine.Store = st, st
	x.reconstruct()
	if again := x.queue(t); again.Number != r.Number || again.State != "queued" {
		t.Fatal("retry after store reopen changed the receipt", again)
	}
	x.d.DispatchOnce(ctx)
	if x.runner.Calls() != before || x.receipt(t, r.Number).State != "queued" {
		t.Fatal("busy receipt was treated as delivery")
	}
	x.idle(t)
	x.d.DispatchOnce(ctx)
	x.reconstruct()
	x.d.DispatchOnce(ctx)
	if x.receipt(t, r.Number).State != "accepted" || strings.Count(x.runner.Calls(), "deliver supervisor\nbounded deferred instruction") != 1 || count(t, st, "sessions") != 2 || count(t, st, "workspaces") != 0 {
		t.Fatal("eligible delivery lost identity, duplicated, or manufactured metadata", x.runner.Calls())
	}
}

func TestDeferredUnavailableMetadataRefusesWithoutArtifacts(t *testing.T) {
	for _, tc := range []struct {
		name, sql, detail string
		want              error
	}{
		{"missing workspace", `UPDATE threads SET workspace='' WHERE id=1`, "workspace", control.ErrNotSupported},
		{"invalid workspace", `UPDATE threads SET workspace='   ' WHERE id=1`, "workspace", control.ErrNotSupported},
		{"missing conversation", `UPDATE sessions SET agent_session_id='' WHERE id=1`, "conversation", control.ErrNotSupported},
		{"invalid conversation", `UPDATE sessions SET agent_session_id='   ' WHERE id=1`, "conversation", control.ErrNotSupported},
		{"missing source", `DELETE FROM sessions WHERE id=10`, "supervisor", ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := establishedDeferredMetadata(t)
			if _, e := x.core.Store.DB.Exec(tc.sql); e != nil {
				t.Fatal(e)
			}
			before := x.runner.Calls()
			events, sessions := count(t, x.core.Store, "events"), count(t, x.core.Store, "sessions")
			for _, proposed := range []bool{false, true} {
				x.caller.Propose = proposed
				r, e := x.api().DeferredSend(context.Background(), control.DeferredSendRequest{Action: "queue", Target: x.target, Key: "metadata-retry", Text: "do not substitute an ordinary send"})
				if !errors.Is(e, tc.want) || strings.Contains(e.Error(), "sql:") || !strings.Contains(e.Error(), tc.detail) || !strings.Contains(e.Error(), "retry") || r.Number != 0 {
					t.Fatalf("want actionable typed %v without SQL/receipt, got %+v %v", tc.want, r, e)
				}
				for _, table := range []string{"deferred_sends", "proposals", "pending_inputs"} {
					if n := count(t, x.core.Store, table); n != 0 {
						t.Fatalf("refusal left %s=%d", table, n)
					}
				}
				if x.runner.Calls() != before || count(t, x.core.Store, "events") != events || count(t, x.core.Store, "sessions") != sessions {
					t.Fatal("refusal performed a worker/input effect")
				}
			}
		})
	}
}

func TestDeferredWorkspaceMetadataRevalidated(t *testing.T) {
	for _, tc := range []struct {
		name, setup, mutate string
		want                string
	}{
		{"canonical path changed", "", `UPDATE threads SET workspace='different' WHERE id=1`, "refused"},
		{"canonical path missing", "", `UPDATE threads SET workspace='' WHERE id=1`, "refused"},
		{"session metadata missing", "", `UPDATE sessions SET thread_id=10 WHERE id=1`, "refused"},
		{"legacy compatible", `INSERT INTO workspaces(id,thread_id,path,remote,state) VALUES(27,1,'legacy','repo','ready')`, `UPDATE deferred_sends SET data=json_remove(data,'$.WorkspaceDir')`, "accepted"},
		{"legacy identity changed", `INSERT INTO workspaces(id,thread_id,path,remote,state) VALUES(27,1,'legacy','repo','ready')`, `UPDATE workspaces SET id=28 WHERE id=27`, "refused"},
		{"legacy binding missing", "", `UPDATE deferred_sends SET data=json_remove(data,'$.WorkspaceDir')`, "refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := establishedDeferredMetadata(t)
			if tc.setup != "" {
				if _, e := x.core.Store.DB.Exec(tc.setup); e != nil {
					t.Fatal(e)
				}
			}
			r := x.queue(t)
			if _, e := x.core.Store.DB.Exec(tc.mutate); e != nil {
				t.Fatal(e)
			}
			x.reconstruct()
			x.idle(t)
			before := x.runner.Calls()
			x.d.DispatchOnce(context.Background())
			got := x.receipt(t, r.Number)
			if got.State != tc.want || strings.Contains(got.Reason, "sql:") {
				t.Fatalf("metadata revalidation: %+v", got)
			}
			if tc.want == "refused" && (x.runner.Calls() != before || count(t, x.core.Store, "pending_inputs") != 0) {
				t.Fatal("changed metadata produced input")
			}
		})
	}
}

func TestDeferredMetadataLostAfterTransport(t *testing.T) {
	x := establishedDeferredMetadata(t)
	before := x.runner.Calls()
	x.d.Transport = func(context.Context, int64) (string, error) {
		_, e := x.core.Store.DB.Exec(`UPDATE sessions SET thread_id=10 WHERE id=1`)
		return "original-run", e
	}
	r, e := x.api().DeferredSend(context.Background(), control.DeferredSendRequest{Action: "queue", Target: x.target, Key: "metadata-race", Text: "bounded instruction"})
	if !errors.Is(e, control.ErrNotSupported) || strings.Contains(e.Error(), "sql:") || !strings.Contains(e.Error(), "retry") || r.Number != 0 {
		t.Fatalf("lost target metadata needs an actionable typed refusal: %+v %v", r, e)
	}
	for _, table := range []string{"deferred_sends", "proposals", "pending_inputs"} {
		if n := count(t, x.core.Store, table); n != 0 {
			t.Fatalf("lost metadata left %s=%d", table, n)
		}
	}
	if x.runner.Calls() != before || count(t, x.core.Store, "sessions") != 2 {
		t.Fatal("lost metadata caused a worker effect")
	}
}

func TestDeferredUnavailableHostOnEstablishedWorker(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			x := establishedDeferredMetadata(t)
			before := x.runner.Calls()
			x.d.Transport = func(context.Context, int64) (string, error) {
				if fail {
					return "", errors.New("isolated unavailable receiver")
				}
				return "", nil
			}
			r, e := x.api().DeferredSend(context.Background(), control.DeferredSendRequest{Action: "queue", Target: x.target, Key: "no-host", Text: "no fallback"})
			if !errors.Is(e, control.ErrNotSupported) || r.Number != 0 || count(t, x.core.Store, "deferred_sends") != 0 || count(t, x.core.Store, "proposals") != 0 || count(t, x.core.Store, "pending_inputs") != 0 || x.runner.Calls() != before {
				t.Fatalf("unavailable host produced artifacts/effects: %+v %v", r, e)
			}
		})
	}
}
