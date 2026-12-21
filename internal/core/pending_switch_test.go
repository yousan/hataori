package core

import (
	"context"
	"encoding/json"
	"reflect"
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
	for _, change := range []string{"agent", "permission", "scope", "unproven store row", "closed", "failed"} {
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
			case "closed", "failed":
				if _, err := f.core.Store.DB.Exec(`UPDATE threads SET state=? WHERE id=?`, change, int64(id)); err != nil {
					t.Fatal(err)
				}
				if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET state=? WHERE id=?`, change, sid); err != nil {
					t.Fatal(err)
				}
			case "unproven store row":
				if _, err := f.core.Store.DB.Exec(`DELETE FROM pending_agent_switch_requests`); err != nil {
					t.Fatal(err)
				}
			}
			if change != "closed" && change != "failed" {
				finishSwitchTurn(t, f, sid)
			}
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

func TestPendingAgentSwitchHeldInputKeepsMetadataAndOriginalKey(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	requestSwitch(t, f, id, "switch", "other")
	files := []control.InputFile{{Name: "existing.txt", Path: "saved-copy"}}
	incoming := []control.IncomingFile{{Name: "picture.png", URL: "service-file"}}
	in := control.Input{Text: "examine", Files: files, Attachments: incoming, Outside: outsideSource}
	if err := f.owner.Send(ctx, id, "original-message", in, control.Deliver); err != nil {
		t.Fatal(err)
	}
	var raw string
	f.core.Store.DB.QueryRow(`SELECT input FROM agent_switch_inputs`).Scan(&raw)
	var body switchInput
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body.Files, files) || !reflect.DeepEqual(body.Attachments, incoming) || !reflect.DeepEqual(body.Outside, outsideSource) {
		t.Fatalf("metadata lost: %+v", body)
	}
	resolved := false
	f.core.Attachments = fileResolver(func(_ context.Context, session int64, client, key string, actual []control.IncomingFile) ([]control.InputFile, error) {
		if key != "original-message" || !reflect.DeepEqual(actual, incoming) {
			t.Fatalf("resolver key=%q files=%+v", key, actual)
		}
		resolved = true
		return []control.InputFile{{Name: "picture.png", Path: "image-copy"}}, nil
	})
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if !resolved {
		t.Fatal("attachment not resolved")
	}
	ev := f.eventsOf(t, id, "turn_started")
	if ev[len(ev)-1]["key"] != "original-message" {
		t.Fatalf("original key lost: %v", ev)
	}
	marks, err := store.CurrentMarks(ctx, f.core.Store.DB, id)
	if err != nil || len(marks) != 1 {
		t.Fatalf("outside provenance lost: %v %v", marks, err)
	}
}

func TestPendingAgentSwitchInternalReceiptsCannotCollideWithPublicKeys(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	for _, key := range []string{"send:s\x00agent-switch-input:1", "switch:s\x00pending-agent-switch:s\x00switch"} {
		if _, err := f.core.Store.DB.Exec(`INSERT INTO inbox(key,data,accepted_at) VALUES(?,?,0)`, key, []byte(`1`)); err != nil {
			t.Fatal(err)
		}
	}
	requestSwitch(t, f, id, "switch", "other")
	if err := f.owner.Send(ctx, id, "first", control.Input{Text: "first"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.eventsOf(t, id, "session_replaced")) != 1 {
		t.Fatal("public switch receipt hid pending application")
	}
	// Bring the destination idle, as its first handoff turn would.
	f.agentEvent(t, sid+1, 1, agent.Event{Kind: agent.SessionReady})
	f.reported(t, sid+1)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.runner.Calls(), "deliver first") {
		t.Fatalf("input was discarded: %s", f.runner.Calls())
	}
}

func TestPendingAgentSwitchRefusedInputDoesNotBlockOtherWork(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	requestSwitch(t, f, id, "one", "other")
	if err := f.owner.Send(ctx, id, "first", control.Input{Text: "retained on refusal"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	second, secondSession := f.running(t, "second")
	requestSwitch(t, f, second, "two", "other")
	finishSwitchTurn(t, f, secondSession)
	calls := 0
	f.core.SwitchCaller = func(_ context.Context, old control.Caller, scope, repo string) (control.Caller, error) {
		calls++
		if calls == 1 {
			return control.Caller{}, ErrForbidden
		}
		return old, nil
	}
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.eventsOf(t, second, "session_replaced")) != 1 {
		t.Fatal("refused input blocked another thread")
	}
	ev := f.eventsOf(t, id, "input_failed")
	if len(ev) != 1 || ev[0]["key"] != "first" || ev[0]["text"] != "retained on refusal" {
		t.Fatalf("refusal evidence: %v", ev)
	}
	var raw string
	if err := f.core.Store.DB.QueryRow(`SELECT input FROM agent_switch_inputs WHERE state='refused'`).Scan(&raw); err != nil || !strings.Contains(raw, "retained on refusal") {
		t.Fatalf("refused payload lost: %q %v", raw, err)
	}
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.eventsOf(t, id, "input_failed")) != 1 {
		t.Fatal("refusal repeated")
	}
}

func TestPendingAgentSwitchHeldInputDoesNotAnswerANewQuestion(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	requestSwitch(t, f, id, "one", "other")
	if err := f.owner.Send(ctx, id, "message", control.Input{Text: "not an answer"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	f.agentEvent(t, sid, 4, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, sid, 5, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "new-question", Text: "question?", NonBlocking: true}})
	f.agentEvent(t, sid, 6, agent.Event{Kind: agent.TurnEnded})
	before := f.runner.Calls()
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(f.runner.Calls(), before+"; "); got != "deliver not an answer" {
		t.Fatalf("held input was not ordinary input: %s", got)
	}
	if state := requestState(t, f, "new-question"); state != "open" {
		t.Fatalf("new question was answered: %s", state)
	}

}

func TestPendingAgentSwitchTakesInputBeforeTheUnavailableMachineQueue(t *testing.T) {
	ctx := context.Background()
	f, id := choiceFixture(t, "build")
	f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"build": {}}}
	f.core.Away = &MachineAway{Status: func(context.Context, string) (control.MachineAvailability, error) {
		return control.MachineAvailability{State: "unavailable"}, nil
	}}
	requestSwitch(t, f, id, "switch", "other")
	for _, key := range []string{"first", "first", "second"} {
		if err := f.owner.Send(ctx, id, key, control.Input{Text: key}, control.Deliver); err != nil {
			t.Fatal(err)
		}
	}
	var held, machine int
	if err := f.core.Store.DB.QueryRow(`SELECT (SELECT count(*) FROM agent_switch_inputs),(SELECT count(*) FROM machine_held_actions)`).Scan(&held, &machine); err != nil {
		t.Fatal(err)
	}
	if held != 2 || machine != 0 {
		t.Fatalf("switch-held=%d machine-held=%d", held, machine)
	}
}

func TestPendingAgentSwitchAcceptedReplayIsNotRepeatedAfterGrantRevocation(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	requestSwitch(t, f, id, "one", "other")
	if err := f.owner.Send(ctx, id, "", control.Input{Text: "unkeyed"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	var raw, input string
	var n int64
	if err := f.core.Store.DB.QueryRow(`SELECT id,caller,input FROM agent_switch_inputs`).Scan(&n, &raw, &input); err != nil {
		t.Fatal(err)
	}
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	before := f.runner.Calls()
	// Restore only the queue row, as after a crash following Send's commit
	// and before cleanup. The private receipt and running turn stay durable.
	if _, err := f.core.Store.DB.Exec(`INSERT INTO agent_switch_inputs(id,thread_id,caller,input,key) VALUES(?,?,?,?,?)`, n, int64(id), raw, input, ""); err != nil {
		t.Fatal(err)
	}
	f.core.SwitchCaller = func(context.Context, control.Caller, string, string) (control.Caller, error) {
		return control.Caller{}, ErrForbidden
	}
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM agent_switch_inputs`).Scan(&left)
	if left != 0 || f.runner.Calls() != before || len(f.eventsOf(t, id, "input_failed")) != 0 {
		t.Fatal("committed input was repeated or falsely refused")
	}
}

func TestPendingAgentSwitchReplayWaitsForItsUnavailableMachine(t *testing.T) {
	ctx := context.Background()
	f, id, sid, _ := awayFixture(t)
	f.core.Agents = map[string]AgentDefaults{"fake": {}, "other": {}}
	requestSwitch(t, f, id, "switch", "other")
	if err := f.owner.Send(ctx, id, "message", control.Input{Text: "kept through outage"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	before := f.runner.Calls()
	for range 2 {
		if err := f.core.ApplyAgentSwitches(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var held, machine int
	f.core.Store.DB.QueryRow(`SELECT (SELECT count(*) FROM agent_switch_inputs),(SELECT count(*) FROM machine_held_actions)`).Scan(&held, &machine)
	if held != 1 || machine != 0 || f.runner.Calls() != before {
		t.Fatalf("outage moved or delivered input: held=%d machine=%d calls=%s", held, machine, f.runner.Calls())
	}
	awayReady(t, f, sid)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.runner.Calls(), "deliver kept through outage") {
		t.Fatalf("input did not resume: %s", f.runner.Calls())
	}
}

func TestPendingAgentSwitchWaitsForUnreportedFirstInput(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "switch", true: "held input"}[cancel], func(t *testing.T) {
			ctx := context.Background()
			f := switchFixture(t)
			id, sid := f.idle(t, "t")
			f.reported(t, sid)
			requestSwitch(t, f, id, "one", "other")
			if err := f.owner.Send(ctx, id, "message", control.Input{Text: "after handoff"}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			if cancel {
				if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input='{"text":"handoff not yet given"}' WHERE id=?`, sid); err != nil {
				t.Fatal(err)
			}
			before := f.runner.Calls()
			if err := f.core.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			if f.runner.Calls() != before || len(f.eventsOf(t, id, "session_replaced")) != 0 {
				t.Fatal("unreported first input was discarded or overtaken")
			}
			f.reported(t, sid)
			if err := f.core.ApplyAgentSwitches(ctx); err != nil {
				t.Fatal(err)
			}
			if cancel {
				if !strings.HasSuffix(f.runner.Calls(), "deliver after handoff") {
					t.Fatalf("held input: %s", f.runner.Calls())
				}
			} else if len(f.eventsOf(t, id, "session_replaced")) != 1 {
				t.Fatal("switch did not resume")
			}
		})
	}
}

func TestPendingAgentSwitchHoldsANewMessageUntilItsHandoff(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.idle(t, "t")
	f.reported(t, sid)
	requestSwitch(t, f, id, "one", "other")
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	// The pending request is gone and no follow-up was queued during the old turn.
	before := f.runner.Calls()
	if err := f.owner.Send(ctx, id, "new-message", control.Input{Text: "after handoff"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if f.runner.Calls() != before {
		t.Fatal("new input overtook handoff")
	}
	f.agentEvent(t, sid+1, 1, agent.Event{Kind: agent.SessionReady})
	// Runner rewrites first_input; the separate committed application still
	// identifies the handoff while its evidence is pending.
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input='{"text":"handoff"}' WHERE id=?`, sid+1); err != nil {
		t.Fatal(err)
	}
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if f.runner.Calls() != before {
		t.Fatal("Ready without handoff let input pass")
	}
	f.reported(t, sid+1)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(f.runner.Calls(), "deliver after handoff") {
		t.Fatalf("input did not resume: %s", f.runner.Calls())
	}
}

func TestPendingAgentSwitchReplayKeepsItsIssuingConversation(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	issuer, issuerSession := f.running(t, "issuer")
	id, sid := f.running(t, "target")
	requestSwitch(t, f, id, "one", "other")
	key := "old-conversation"
	caller := switchCaller()
	caller.AsksIn = issuer
	caller.ProposeOutside = true
	caller.ConversationKey = &key
	if err := f.core.As(caller).Send(ctx, id, "message", control.Input{Text: "old conversation input"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	markOutside(t, f.core, issuer, key)
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET outside_key='new-conversation' WHERE id=?`, issuerSession); err != nil {
		t.Fatal(err)
	}
	f.core.SwitchCaller = func(_ context.Context, old control.Caller, scope, repo string) (control.Caller, error) {
		fresh := old
		fresh.ConversationKey = nil
		return fresh, nil
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	before := f.runner.Calls()
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if f.runner.Calls() != before || len(f.eventsOf(t, id, "input_failed")) != 1 {
		t.Fatal("old conversation's outside policy was bypassed")
	}
	var proposals int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM proposals`).Scan(&proposals)
	if proposals != 0 {
		t.Fatal("replay created a new proposal")
	}
}

func TestPendingAgentSwitchReplayRefusesARevokedChatLink(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	id, sid := f.running(t, "t")
	f.core.People = people.New([]people.Person{{Name: "owner", IDs: []string{"chat:person"}}}, "owner", nil)
	sc := f.core.Scopes["s"]
	sc.ShowIn = []string{"chat:mirror"}
	f.core.Scopes["s"] = sc
	if _, err := f.core.Store.DB.Exec(`INSERT INTO links(thread_id,client,channel,thread,made_by,created_at,since,opened) VALUES(?,'chat','mirror','mirror-thread','owner',0,0,0)`, int64(id)); err != nil {
		t.Fatal(err)
	}
	requestSwitch(t, f, id, "one", "other")
	caller := switchCaller()
	caller.From = "chat:person"
	if err := f.core.As(caller).Send(ctx, id, "message", control.Input{Text: "from removed mirror", Link: &control.LinkRef{Client: "chat", Channel: "mirror", Thread: "mirror-thread"}}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	sc.ShowIn = nil
	f.core.Scopes["s"] = sc
	f.core.SwitchCaller = func(_ context.Context, old control.Caller, scope, repo string) (control.Caller, error) {
		return old, nil
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, sid)
	before := f.runner.Calls()
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if f.runner.Calls() != before || len(f.eventsOf(t, id, "input_failed")) != 1 {
		t.Fatal("revoked mirror input was replayed")
	}
}

func TestPendingAgentSwitchTerminalInputNeedsNoMachineConnection(t *testing.T) {
	ctx := context.Background()
	f, id, sid, _ := awayFixture(t)
	f.core.Agents = map[string]AgentDefaults{"fake": {}, "other": {}}
	requestSwitch(t, f, id, "switch", "other")
	if err := f.owner.Send(ctx, id, "message", control.Input{Text: "retained"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if err := f.core.CancelAgentSwitch(ctx, switchCaller(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`UPDATE threads SET state='closed' WHERE id=?`, int64(id)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET state='closed' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.core.ApplyAgentSwitches(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.eventsOf(t, id, "input_failed")) != 1 {
		t.Fatal("terminal input waited for its unavailable machine or repeated refusal")
	}
	var refused int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM agent_switch_inputs WHERE state='refused'`).Scan(&refused)
	if refused != 1 {
		t.Fatal("terminal input lost its retained payload")
	}
}
