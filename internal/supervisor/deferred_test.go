package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

// A record-only queue peer exercises the actual limiter and durable accounting
// without a CLI, host process, model turn or wake.
type deferredBudgetPeer struct {
	control.API
	c        *core.Core
	now      time.Time
	requests []control.DeferredSendRequest
}

func (p *deferredBudgetPeer) DeferredSend(ctx context.Context, r control.DeferredSendRequest) (control.DeferredSend, error) {
	p.requests = append(p.requests, r)
	if r.Action == "inspect" || r.Action == "cancel" {
		return control.DeferredSend{Number: r.Number, State: "cancelled"}, nil
	}
	var n int64
	var raw string
	err := p.c.Store.DB.QueryRowContext(ctx, `SELECT id,data FROM deferred_sends WHERE issuer=1 AND key=?`, r.Key).Scan(&n, &raw)
	if err == nil {
		var saved struct{ Text string }
		json.Unmarshal([]byte(raw), &saved)
		if saved.Text != r.Text {
			return control.DeferredSend{}, control.ErrForbidden
		}
		return control.DeferredSend{Number: n, State: "queued", Target: r.Target}, nil
	}
	if r.Action == "find" {
		return control.DeferredSend{State: "absent"}, nil
	}
	data, _ := json.Marshal(map[string]any{"From": ID("c1"), "Text": r.Text})
	err = p.c.Store.DB.QueryRowContext(ctx, `INSERT INTO deferred_sends(scope,issuer,key,target,session,state,data,created_at,updated_at) VALUES('c1',1,?,2,2,'cancelled',?,?,?) RETURNING id`, r.Key, string(data), p.now.UnixMilli(), p.now.UnixMilli()).Scan(&n)
	return control.DeferredSend{Number: n, State: "queued", Target: r.Target}, err
}

func TestDeferredBudgetRetryAtLimitAndRestart(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	now := time.Now().UTC()
	for i := 1; i <= 2; i++ {
		if _, e := c.Store.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(?,'c1',?,'owner','idle',0,0)`, i, fmt.Sprint(i)); e != nil {
			t.Fatal(e)
		}
		if _, e := c.Store.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(?,?,'fake','idle',0,0)`, i, i); e != nil {
			t.Fatal(e)
		}
	}
	p := &deferredBudgetPeer{c: c, now: now}
	newBudget := func() *Budget {
		return &Budget{Core: c, Scope: "c1", Clock: at(now), Zone: time.UTC, Log: c.Log, Limits: Limits{Sends: 1, Tokens: 1}}
	}
	b := newBudget()
	r := control.DeferredSendRequest{Action: "queue", Target: 2, Key: "stable", Text: "follow up"}
	got, e := b.API(p).DeferredSend(ctx, r)
	if e != nil {
		t.Fatal(e)
	}
	for range 2 {
		b = newBudget() // all in-memory granted state is lost
		if u, e := b.Used(ctx); e != nil || u.Sends != 1 {
			t.Fatalf("durable reservation: %+v %v", u, e)
		}
		again, e := b.API(p).DeferredSend(ctx, r)
		if e != nil || again.Number != got.Number {
			t.Fatalf("lost reply retry at limit: %+v %v", again, e)
		}
	}
	other := r
	other.Key = "another"
	if _, e = b.API(p).DeferredSend(ctx, other); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("new queue bypassed send budget", e)
	}
	// Linked proposal and eventual input must not count the same grant again.
	for _, ev := range []struct{ kind, raw string }{
		{"proposal_made", `{"from":"supervisor:c1","deferred":1}`},
		{"input", `{"from":"supervisor:c1","via":"deferred"}`},
	} {
		if _, e = c.Store.DB.Exec(`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('c1','',1,?,?,?)`, now.UnixMilli(), ev.kind, ev.raw); e != nil {
			t.Fatal(e)
		}
	}
	if u, e := newBudget().Used(ctx); e != nil || u.Sends != 1 {
		t.Fatalf("queue/proposal/input double charge: %+v %v", u, e)
	}
	if _, e = b.API(p).DeferredSend(ctx, control.DeferredSendRequest{Action: "cancel", Number: got.Number}); e != nil {
		t.Fatal(e)
	}
	if u, e := newBudget().Used(ctx); e != nil || u.Sends != 1 {
		t.Fatalf("cancellation refunded a grant: %+v %v", u, e)
	}
}

func TestDeferredMCPHasSeparateExplicitTools(t *testing.T) {
	for _, name := range []string{ToolDefer, ToolDeferred, ToolCancelDeferred} {
		var found bool
		for _, tool := range tools {
			if tool.Name == name {
				found = true
				if tool.InputSchema == nil {
					t.Fatal("untyped tool", name)
				}
			}
		}
		if !found {
			t.Fatal("missing tool", name)
		}
	}
	c := remindStore(t)
	p := &deferredBudgetPeer{c: c, now: time.Now()}
	m := &MCP{Dial: func() (control.API, error) { return p, nil }, Scope: "c1"}
	if _, e := m.call(context.Background(), ToolDefer, []byte(`{"number":2,"text":"later"}`)); e == nil {
		t.Fatal("queue accepted no stable retry key")
	}
	// Inspection is never an immediate send or an answer.
	if text, e := m.call(context.Background(), ToolDeferred, []byte(`{"number":7}`)); e != nil || !strings.Contains(text, `"number":7`) {
		t.Fatal(text, e)
	}
	if len(p.requests) == 0 || p.requests[len(p.requests)-1].Action != "inspect" {
		t.Fatal(p.requests)
	}
}

// Use the real core admission and limiter, not the queue peer above. Only
// isolated database metadata is involved; a missing runner precludes effects.
func TestDeferredEstablishedMetadataThroughMCPBudget(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	now := time.Now().UTC()
	c.Machine = &session.Machine{Store: c.Store, Now: func() time.Time { return now }}
	c.People = people.New([]people.Person{{Name: "sv", IDs: []string{ID("c1")}}}, "owner", map[string][]string{"c1": {"sv"}})
	c.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,repo,workspace,started_by,state,confined,kind,created_at,updated_at) VALUES(1,'c1','sv','','','owner','running',1,'supervisor',0,0)`,
		`INSERT INTO threads(id,scope,key,repo,workspace,started_by,state,created_at,updated_at) VALUES(2,'c1','worker','repo','','owner','running',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,agent_session_id,state,created_at,updated_at) VALUES(1,1,'fake','source','running',0,0),(2,2,'fake','original-worker','running',0,0)`,
	} {
		if _, e := c.Store.DB.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	caller := control.Caller{From: ID("c1"), AsksIn: 1, Scopes: []string{"c1"}, May: control.OpRead | control.OpSend, RefuseBusy: true, OrdinaryOnly: true, DeferInput: true}
	c.Deferred = &core.DeferredInputs{Core: c, Policy: func(string, control.ThreadID) (control.Caller, []string, error) {
		return caller, []string{"repo"}, nil
	}, Transport: func(context.Context, int64) (string, error) { return "original-run", nil }}
	newBudget := func() *Budget {
		return &Budget{Core: c, Scope: "c1", Clock: at(now), Zone: time.UTC, Log: c.Log, Limits: Limits{Sends: 1}}
	}
	b := newBudget()
	m := &MCP{Scope: "c1", Dial: func() (control.API, error) { return b.API(c.As(caller)), nil }}
	args := []byte(`{"number":2,"key":"same-retry","text":"bounded instruction"}`)
	if _, e := m.call(ctx, ToolDefer, args); e == nil || !strings.HasPrefix(e.Error(), "not allowed:") || !strings.Contains(e.Error(), "workspace") || strings.Contains(e.Error(), "sql:") {
		t.Fatal("missing metadata exposed an internal failure", e)
	}
	if u, e := b.Used(ctx); e != nil || u.Sends != 0 {
		t.Fatal("failed admission reserved a send", u, e)
	}
	var n int
	if e := c.Store.DB.QueryRow(`SELECT count(*) FROM deferred_sends`).Scan(&n); e != nil || n != 0 {
		t.Fatal("failed tool call is not a receipt", n, e)
	}
	if _, e := c.Store.DB.Exec(`UPDATE threads SET workspace='fixture-workspace' WHERE id=2`); e != nil {
		t.Fatal(e)
	}
	text, e := m.call(ctx, ToolDefer, args)
	if e != nil {
		t.Fatal(e)
	}
	var first control.DeferredSend
	if e = json.Unmarshal([]byte(text), &first); e != nil || first.Number <= 0 || first.State != "queued" || first.Session != 2 {
		t.Fatal("supported established metadata did not return a receipt", text, e)
	}
	b = newBudget() // reconstruct the limiter from durable accounting
	text, e = m.call(ctx, ToolDefer, args)
	var again control.DeferredSend
	if e != nil || json.Unmarshal([]byte(text), &again) != nil || again.Number != first.Number {
		t.Fatal("retry at the send limit did not reuse its receipt", text, e)
	}
	if u, e := b.Used(ctx); e != nil || u.Sends != 1 {
		t.Fatal("receipt was uncharged or double charged", u, e)
	}
	if _, e = m.call(ctx, ToolDefer, []byte(`{"number":2,"key":"new-key","text":"new instruction"}`)); e == nil || !strings.HasPrefix(e.Error(), "not allowed:") {
		t.Fatal("a new key bypassed the send limit", e)
	}
	if e := c.Store.DB.QueryRow(`SELECT count(*) FROM workspaces`).Scan(&n); e != nil || n != 0 {
		t.Fatal("admission manufactured a legacy workspace", n, e)
	}
}
