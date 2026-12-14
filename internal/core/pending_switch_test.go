package core

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

func switchCaller() control.Caller {
	return control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
}

func requestSwitch(t *testing.T, f *fixture, id control.ThreadID, key, target string) {
	t.Helper()
	if err := f.core.RequestAgentSwitch(context.Background(), switchCaller(), control.SwitchAgentRequest{ID: id, Key: key, Agent: target}); err != nil {
		t.Fatal(err)
	}
}

func finishSwitchTurn(t *testing.T, f *fixture, sid int64) {
	t.Helper()
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded})
	f.reported(t, sid)
}

func TestPendingAgentSwitchReplacesAndCancels(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "replace", true: "cancel"}[cancel], func(t *testing.T) {
			ctx := context.Background()
			f := switchFixture(t)
			f.core.Agents["latest"] = AgentDefaults{}
			id, sid := f.running(t, "t")
			requestSwitch(t, f, id, "one", "other")
			requestSwitch(t, f, id, "one", "other")
			requestSwitch(t, f, id, "two", "latest")
			requestSwitch(t, f, id, "one", "other") // redelivery cannot replace the newer request
			if err := f.core.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			if len(f.eventsOf(t, id, "session_replaced")) != 0 || f.threadState(t, id) != control.Running {
				t.Fatal("running turn changed")
			}
			p, ok, err := f.core.Store.PendingSwitch(ctx, int64(id))
			if err != nil || !ok || p.Agent != "latest" || p.AskedBy != "owner" {
				t.Fatalf("pending %+v %v %v", p, ok, err)
			}
			if n := len(f.eventsOf(t, id, "agent_switch")); n != 2 {
				t.Fatalf("%d waiting notices, want 2", n)
			}
			if cancel {
				if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
					t.Fatal(err)
				}
				requestSwitch(t, f, id, "two", "latest")
			}
			finishSwitchTurn(t, f, sid)
			for range 2 {
				if err := f.core.ApplyAgentSwitches(ctx); err != nil {
					t.Fatal(err)
				}
			}
			events := f.eventsOf(t, id, "session_replaced")
			if cancel {
				if len(events) != 0 {
					t.Fatalf("cancelled switch applied: %v", events)
				}
			} else if len(events) != 1 || events[0]["agent"] != "latest" {
				t.Fatalf("replacements: %v", events)
			}
			if _, ok, err := f.core.Store.PendingSwitch(ctx, int64(id)); err != nil || ok {
				t.Fatalf("pending remains: %v %v", ok, err)
			}
		})
	}
}

func TestPendingAgentSwitchChecksAgainAndRefusesOnce(t *testing.T) {
	for _, change := range []string{"agent", "permission", "scope", "unproven store row"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			f := switchFixture(t)
			id, sid := f.running(t, "t")
			requestSwitch(t, f, id, "one", "other")
			want := "not_allowed"
			switch change {
			case "agent":
				delete(f.core.Agents, "other")
				want = "agent_not_configured"
			case "permission":
				f.core.People = people.New([]people.Person{{Name: "new-owner"}}, "new-owner", nil)
			case "scope":
				delete(f.core.Scopes, "s")
			case "unproven store row":
				if _, err := f.core.Store.DB.Exec(`DELETE FROM pending_agent_switch_requests`); err != nil {
					t.Fatal(err)
				}
			}
			finishSwitchTurn(t, f, sid)
			for range 3 {
				if err := f.core.ApplyAgentSwitches(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if len(f.eventsOf(t, id, "session_replaced")) != 0 {
				t.Fatal("refused switch applied")
			}
			evs := f.eventsOf(t, id, "agent_switch")
			if len(evs) != 2 || evs[1]["state"] != "not_applied" || evs[1]["reason"] != want {
				t.Fatalf("notices: %v", evs)
			}
		})
	}
}

func TestPendingAgentSwitchHoldsInputsAndCancelReleasesInOrder(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	requestSwitch(t, f, id, "one", "other")
	before := f.runner.Calls()
	for _, key := range []string{"first", "first", "second"} {
		if err := f.owner.Send(ctx, id, key, control.Input{Text: key}, control.Interrupt); err != nil {
			t.Fatal(err)
		}
	}
	if f.runner.Calls() != before {
		t.Fatal("queued input reached or interrupted the running agent")
	}
	var n int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM agent_switch_inputs`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d held inputs, want 2", n)
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.runner.Calls(), "deliver first") {
		t.Fatalf("calls: %s", f.runner.Calls())
	}
	// The first held input's turn completes before the second is released.
	f.agentEvent(t, sid, 4, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, sid, 5, agent.Event{Kind: agent.TurnEnded})
	f.reported(t, sid)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.runner.Calls(), "deliver second") {
		t.Fatalf("calls: %s", f.runner.Calls())
	}
}

func TestPendingAgentSwitchRecordAndNoticeRollbackTogether(t *testing.T) {
	f := switchFixture(t)
	id, _ := f.running(t, "t")
	f.core.Store.CheckEvent = func(e control.Event) error {
		if e.Kind == "agent_switch" {
			return store.ErrPendingSwitchInvalid
		}
		return control.CheckEvent(e)
	}
	if err := f.core.RequestAgentSwitch(context.Background(), switchCaller(), control.SwitchAgentRequest{ID: id, Key: "one", Agent: "other"}); err == nil {
		t.Fatal("request succeeded without notice")
	}
	if _, ok, err := f.core.Store.PendingSwitch(context.Background(), int64(id)); err != nil || ok {
		t.Fatalf("partial record %v %v", ok, err)
	}
}
