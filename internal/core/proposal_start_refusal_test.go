package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

func TestProposedStartWithoutPermittedLocalMachineIsRefused(t *testing.T) {
	for _, machines := range [][]string{{}, {"worker"}} {
		t.Run(fmt.Sprint("machines=", machines), func(t *testing.T) {
			f, proposer, asksIn, _ := proposalFixture(t)
			sc := f.core.Scopes["s"]
			sc.Machines = machines
			f.core.Scopes["s"] = sc
			threads := count(t, f.core.Store, "threads")
			_, err := proposer.Start(context.Background(), control.StartRequest{Key: "restricted", Scope: "s", Input: control.Input{Text: "work"}})
			if !errors.Is(err, session.ErrRefused) || errors.Is(err, control.ErrProposed) {
				t.Fatalf("start: %v", err)
			}
			if n := count(t, f.core.Store, "proposals"); n != 0 {
				t.Fatalf("%d proposals stored", n)
			}
			if got := count(t, f.core.Store, "threads"); got != threads {
				t.Fatalf("%d threads, want %d", got, threads)
			}
			if ev := eventsOf(t, f, asksIn, "proposal_made"); len(ev) != 0 {
				t.Fatalf("proposal_made: %v", ev)
			}
		})
	}
}

func TestProposedStartRetryKeepsProposalAfterMachineRestriction(t *testing.T) {
	ctx := context.Background()
	f, proposer, asksIn, _ := proposalFixture(t)
	r := control.StartRequest{Key: "retry", Scope: "s", Input: control.Input{Text: "work"}}
	_, err := proposer.Start(ctx, r)
	first := proposalOf(t, err)
	sc := f.core.Scopes["s"]
	sc.Machines = []string{}
	f.core.Scopes["s"] = sc
	_, err = proposer.Start(ctx, r)
	if got := proposalOf(t, err); got != first {
		t.Fatalf("proposal %d, want %d", got, first)
	}
	if n := count(t, f.core.Store, "proposals"); n != 1 {
		t.Fatalf("%d proposals stored", n)
	}
	if ev := eventsOf(t, f, asksIn, "proposal_made"); len(ev) != 1 {
		t.Fatalf("proposal_made: %v", ev)
	}
}

func TestApprovedStartMachineRefusalReasons(t *testing.T) {
	for _, tc := range []struct {
		name, machine, code string
		change              func(*testing.T, *Core)
	}{
		{"scope restriction", "", "scope_machine_forbidden", func(_ *testing.T, c *Core) {
			sc := c.Scopes["s"]
			sc.Machines = []string{}
			c.Scopes["s"] = sc
		}},
		{"unconfigured explicit machine", "worker", "machine_not_configured", func(*testing.T, *Core) {}},
		{"unconfigured explicit placement machine", "worker", "machine_not_configured", func(_ *testing.T, c *Core) {
			c.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{}}
		}},
		{"deconfigured explicit placement machine", "local", "machine_not_configured", func(t *testing.T, c *Core) {
			c.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}}}
			if _, err := c.Store.DB.Exec(`UPDATE machines SET configured = 0 WHERE key = 'local'`); err != nil {
				t.Fatal(err)
			}
		}},
		{"refused explicit machine", "local", "machine_refused", func(_ *testing.T, c *Core) {
			c.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f, proposer, asksIn, _ := proposalFixture(t)
			threads := count(t, f.core.Store, "threads")
			_, err := proposer.Start(ctx, control.StartRequest{Key: "machine", Scope: "s", Machine: tc.machine, Input: control.Input{Text: "work"}})
			proposalOf(t, err)
			tc.change(t, f.core)
			d, err := f.owner.Thread(ctx, asksIn, 0, 0)
			if err != nil || len(d.Requests) != 1 {
				t.Fatalf("requests: %+v %v", d.Requests, err)
			}
			if err := f.owner.Answer(ctx, d.Requests[0].ID, control.Answer{Allow: true}); err != nil {
				t.Fatal(err)
			}
			ev := eventsOf(t, f, asksIn, "proposal_answered")
			if len(ev) != 1 {
				t.Fatalf("proposal_answered: %v", ev)
			}
			var got struct {
				Outcome    string `json:"outcome"`
				ReasonCode string `json:"reason_code"`
				Reason     string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(ev[0]), &got); err != nil {
				t.Fatal(err)
			}
			if got.Outcome != "failed" || got.ReasonCode != tc.code || got.Reason == "" {
				t.Fatalf("proposal_answered: %v", ev)
			}
			if got := count(t, f.core.Store, "threads"); got != threads {
				t.Fatalf("%d threads, want %d", got, threads)
			}
		})
	}
}

// Confined starts run directly, rather than creating proposals. Exercise
// the real refusal and its classification without changing proposal kinds.
func TestSupervisorStartConflictReasonIsNotNoInput(t *testing.T) {
	k := newKinds(t)
	k.start(t, control.KindSupervisor, "own")
	_, err := k.try(control.KindSupervisor, "second")
	if !errors.Is(err, session.ErrRefused) {
		t.Fatalf("start: %v", err)
	}
	outcome, reason := proposalOutcome(err)
	if outcome != proposalFailed || reason.code != "supervisor_thread_open" || reason.text == "" {
		t.Fatalf("outcome %q, reason %+v, error %v", outcome, reason, err)
	}
}
