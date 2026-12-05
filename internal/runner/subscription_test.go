package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

func TestSubscriptionRefusedSteerReleasesCodecForOwner(t *testing.T) {
	c := codex.NewCodec(agent.Spec{}, codex.Options{})
	x := storedReader(t, c)
	x.r.Machine = &session.Machine{Store: x.r.Store}
	x.r.RevalidatePending = func(context.Context, int64, int64) error { return core.ErrForbidden }
	if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(1,1,'{"text":"member steer"}')`); err != nil {
		t.Fatal(err)
	}
	c.Open()
	f, err := os.Open("../agent/codex/testdata/0.163.0/steer/wire.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 4<<20)
	refused := false
	for scan.Scan() {
		var line struct {
			Dir string          `json:"dir"`
			Msg json.RawMessage `json:"msg"`
		}
		if err := json.Unmarshal(scan.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(line.Msg, &msg); err != nil {
			t.Fatal(err)
		}
		if line.Dir == "send" {
			if msg.Method == "turn/steer" {
				a, err := c.Input(agent.Input{ID: "1", Text: "member steer"})
				if err != nil || len(a.Write) != 1 {
					t.Fatalf("capture did not produce a steer: %+v %v", a, err)
				}
				if err := x.r.act(x.lv, a); !errors.Is(err, core.ErrForbidden) {
					t.Fatalf("steer was not refused: %v", err)
				}
				refused = true
			}
			continue
		}
		if refused && len(msg.ID) > 0 {
			continue // the refused request never reaches the server
		}
		c.Decode(agent.Output, line.Msg)
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if !refused {
		t.Fatal("capture had no steer")
	}
	a, err := c.Input(agent.Input{ID: "owner-next", Text: "continue"})
	if err != nil || len(a.Write) != 1 {
		t.Fatalf("refused steer blocked the next owner input: %+v %v", a, err)
	}
}

func TestSubscriptionCodecHeldInputRecheckedAtWrite(t *testing.T) {
	for _, id := range []string{"1", firstInputID} {
		t.Run(id, func(t *testing.T) {
			x := storedReader(t, claudeCodec(t))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			shared := true
			c := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log, People: people.New([]people.Person{{Name: "owner"}, {Name: "member", IDs: []string{"chat:m"}}}, "owner", map[string][]string{"s": {"member"}}), Subscriptions: &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return shared }}}
			x.r.PrepareInitial = c.PrepareInitial
			x.r.RevalidateInitial = c.RevalidateInitial
			x.r.RevalidatePending = c.RevalidatePending
			x.hooks(hookLine("start", captured(t, "plain/hooks/01-SessionStart.json", nil)), hookLine("prompt", captured(t, "plain/hooks/02-UserPromptSubmit.json", nil)))
			x.step() // the real captured running turn makes the codec retain new input
			text := "accepted while billing is shared"
			if id == firstInputID {
				if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='idle' WHERE id=1`); err != nil {
					t.Fatal(err)
				}
				if err := x.r.Machine.Apply(context.Background(), 1, session.Input{Kind: session.Send, Principal: "member", From: "chat:m", Text: text}); err != nil {
					t.Fatal(err)
				}
				b, _ := json.Marshal(firstInput{Principal: "member", From: "chat:m", Text: text, Sent: true})
				if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=1`, string(b)); err != nil {
					t.Fatal(err)
				}
			} else {
				b, _ := json.Marshal(session.PendingInput{Input: control.Input{Text: text}, Origin: &session.InputOrigin{Principal: "member", From: "chat:m", Text: text}})
				if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(1,1,?)`, string(b)); err != nil {
					t.Fatal(err)
				}
			}
			a, err := x.lv.codec.Input(agent.Input{ID: id, Text: text})
			if err != nil || len(a.Keys)+len(a.Write) > 0 {
				t.Fatalf("input was not held: %+v %v", a, err)
			}
			shared = false
			x.hooks(hookLine("stop", captured(t, "plain/hooks/03-Stop.json", nil)))
			b := x.r.read(x.lv)
			writes := 0
			var refused agent.Actions
			for _, a := range b.actions {
				if len(a.Inputs) == 0 {
					continue
				}
				writes++
				refused = a
				if err := x.r.act(x.lv, a); !errors.Is(err, core.ErrForbidden) {
					t.Fatalf("held input reached transport: %v", err)
				}
			}
			if writes == 0 {
				t.Fatal("capture did not release held input")
			}
			if err := x.r.act(x.lv, refused); !errors.Is(err, core.ErrForbidden) {
				t.Fatalf("withdrawn action retry reached transport: %v", err)
			}
			now := time.Now()
			for i := 0; i < 5; i++ {
				a := x.lv.codec.Tick(now.Add(time.Duration(i) * time.Second))
				if len(a.Inputs) == 0 {
					continue
				}
				t.Fatalf("codec retained a definitively refused input: %+v", a.Inputs)
			}

		})
	}
}

type subscriptionHeldCodec struct {
	agent.Codec
	inputs []string
}

func (c *subscriptionHeldCodec) Input(in agent.Input) (agent.Actions, error) {
	c.inputs = append(c.inputs, in.ID)
	return agent.Actions{}, nil
}

func (c *subscriptionHeldCodec) RefuseInput(ids []string, reason agent.Reason) agent.Actions {
	var a agent.Actions
	for _, id := range ids {
		a.Events = append(a.Events, agent.Event{Kind: agent.TurnEnded, Input: id, Status: agent.Failed, Reason: reason})
	}
	return a
}

func TestSubscriptionRefusedBatchRecoversOwnerInputsOnceInOrder(t *testing.T) {
	x := storedReader(t, &subscriptionHeldCodec{})
	x.r.Machine = &session.Machine{Store: x.r.Store}
	denied := false
	x.r.RevalidatePending = func(_ context.Context, _, id int64) error {
		if denied && id == 2 {
			return core.ErrForbidden
		}
		return nil
	}
	for _, id := range []int{1, 2, 3, 4} {
		if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(?,1,'{"text":"retained"}')`, id); err != nil {
			t.Fatal(err)
		}
	}
	// Row 1's original Deliver is delayed; rows 2 and 3 reach the codec first.
	for _, id := range []int64{2, 3} {
		if err := x.r.handOver(x.lv, id, false, func() (agent.Actions, error) { return agent.Actions{}, nil }); err != nil {
			t.Fatal(err)
		}
	}
	denied = true
	if err := x.r.act(x.lv, agent.Actions{Inputs: []string{"2", "3"}, Write: [][]byte{[]byte("unsent batch")}}); !errors.Is(err, core.ErrForbidden) {
		t.Fatal(err)
	}
	if !x.lv.warmPending || !x.lv.pending {
		t.Fatal("unsent batch did not schedule recovery")
	}
	if err := x.r.act(x.lv, agent.Actions{Inputs: []string{"3"}, Write: [][]byte{[]byte("later owner action")}}); !errors.Is(err, core.ErrMachineUnchecked) {
		t.Fatalf("later action overtook the unsent batch: %v", err)
	}
	// A newly arriving owner input must wait behind the retained owner input.
	if err := x.r.handOver(x.lv, 4, false, func() (agent.Actions, error) {
		t.Fatal("new input overtook recovery")
		return agent.Actions{}, nil
	}); !errors.Is(err, core.ErrMachineUnchecked) {
		t.Fatal(err)
	}
	// Rebuild the codec as the next poll does, then replay the durable horizon.
	c := &subscriptionHeldCodec{}
	x.lv.codec, x.lv.handed, x.lv.warmPending = c, nil, false
	x.r.handOverPending(x.lv)
	if !reflect.DeepEqual(c.inputs, []string{"1", "3", "4"}) {
		t.Fatalf("recovery lost or reordered owner input: %v", c.inputs)
	}
	if err := x.r.handOver(x.lv, 1, false, func() (agent.Actions, error) {
		t.Fatal("delayed original Deliver duplicated the recovered input")
		return agent.Actions{}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriptionDeferredAcknowledgementAllowsReusedPendingID(t *testing.T) {
	f := newDeferredProgress(t, "start", agent.AllowAll)
	_, _, response, started, user, _, _ := deferredNative(t)
	f.queueCrash("before pending dispatch")
	f.pump()
	f.pump()
	if f.p.count() != 1 {
		t.Fatalf("deferred input was not submitted: %d", f.p.count())
	}
	var original int64
	if err := f.x.r.Store.DB.QueryRow(`SELECT id FROM pending_inputs WHERE session_id=1`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	f.append(response, started, user)
	f.pump()
	var count int
	if err := f.x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE session_id=1`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("captured acknowledgement did not retire input: %d %v", count, err)
	}
	if err := f.owner.Send(context.Background(), 1, "owner-after-deferred", control.Input{Text: "owner input after acknowledgement"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	var reused int64
	if err := f.x.r.Store.DB.QueryRow(`SELECT id FROM pending_inputs WHERE session_id=1`).Scan(&reused); err != nil || reused != original {
		t.Fatalf("fixture did not exercise SQLite ID reuse: %d %d %v", original, reused, err)
	}
	if f.p.ordinaryCount() != 1 {
		t.Fatal("acknowledged deferred input blocked the next owner input")
	}
}

func TestSubscriptionAnswerReceiptReleasesReusedPendingID(t *testing.T) {
	for _, state := range []string{"complete", "refused"} {
		t.Run(state, func(t *testing.T) {
			x := storedReader(t, &subscriptionHeldCodec{})
			x.r.Machine = &session.Machine{Store: x.r.Store}
			if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,request,data,receipt_key) VALUES(1,1,'question','{}','receipt')`); err != nil {
				t.Fatal(err)
			}
			x.lv.handed = map[int64]bool{1: true}
			if err := x.r.resolveActionInputs(x.lv, `["answer:1:receipt"]`, state); err != nil {
				t.Fatal(err)
			}
			result, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(session_id,data) VALUES(1,'{"text":"owner input"}')`)
			if err != nil {
				t.Fatal(err)
			}
			id, err := result.LastInsertId()
			if err != nil || id != 1 {
				t.Fatalf("fixture did not reuse the retired answer ID: %d %v", id, err)
			}
			delivered := false
			if err := x.r.handOver(x.lv, id, false, func() (agent.Actions, error) {
				delivered = true
				return agent.Actions{}, nil
			}); err != nil || !delivered {
				t.Fatalf("retired answer blocked new input: %v", err)
			}
		})
	}
}

func TestSubscriptionWebhookCompletesThroughRealRunner(t *testing.T) {
	f := newFixture(t, options{}) // fake pipe agent; no terminal or external service
	f.core.People = people.New([]people.Person{{Name: "owner", IDs: []string{ownerFrom}}, {Name: "hook", IDs: []string{"chat:hook"}}}, "owner", map[string][]string{"s": {"hook"}})
	f.core.Subscriptions = &core.Subscriptions{}
	f.run.PrepareInitial = f.core.PrepareInitial
	f.run.RevalidateInitial = f.core.RevalidateInitial
	f.run.RevalidatePending = f.core.RevalidatePending
	a := f.core.As(control.Caller{From: "chat:hook", Webhook: true, Scopes: []string{"s"}, May: all})
	_, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "hook", Thread: "t", Repo: "file:///unused", Input: control.Input{Text: "text hello\nend"}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "webhook turn end", 5*time.Second, f.has("turn_ended", 1))
	var reason string
	if err := f.st.DB.QueryRow(`SELECT coalesce(reason,'') FROM turns ORDER BY id DESC LIMIT 1`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason == string(agent.NotDelivered) {
		t.Fatal("webhook provenance lost during launch")
	}
}

func TestSubscriptionWebhookSurvivesCannotResumeReplacement(t *testing.T) {
	conv := t.TempDir()
	f := newFixture(t, options{idlePeriod: 300 * time.Millisecond, conversations: conv})
	f.core.People = people.New([]people.Person{{Name: "owner", IDs: []string{ownerFrom}}, {Name: "hook", IDs: []string{"chat:hook"}}}, "owner", map[string][]string{"s": {"hook"}})
	f.core.Subscriptions = &core.Subscriptions{}
	f.run.PrepareInitial = f.core.PrepareInitial
	f.run.RevalidateInitial = f.core.RevalidateInitial
	f.run.RevalidatePending = f.core.RevalidatePending
	f.start("reply first")
	waitFor(t, "asleep", 15*time.Second, func() bool { return sessionState(t, f.st, 1) == "asleep" })
	waitFor(t, "owned fake agent ended", 15*time.Second, func() bool { return !agentAlive(t, f.root, 1) })
	files, _ := filepath.Glob(filepath.Join(conv, "*"))
	for _, p := range files {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	} // expire only this test's fake conversation
	a := f.core.As(control.Caller{From: "chat:hook", Webhook: true, Scopes: []string{"s"}, May: all})
	send(t, a, thread, "hook-wake", "reply preserved")
	waitFor(t, "replacement reply", 15*time.Second, func() bool {
		for _, e := range f.eventData("text") {
			if e["text"] == "preserved" && e["session"] == 2.0 {
				return true
			}
		}
		return false
	})
	if len(f.eventData("session_replaced")) != 1 {
		t.Fatal("cannot-resume path was not exercised")
	}
}
