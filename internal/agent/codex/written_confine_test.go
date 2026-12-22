package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// Compose existing genuine captures to exercise replay ordering. Only request
// and thread correlation IDs are relocated; no result or notification is invented.
type confinedWrittenCapture struct {
	initialize, thread, limits, notification []byte
	turnReply, turnStarted, user, completed  []byte
	steerReply                               []byte
	text                                     string
}

func readConfinedWrittenCapture(t *testing.T) confinedWrittenCapture {
	t.Helper()
	var f confinedWrittenCapture
	for _, l := range replay(t, "supervisor_gate") {
		if l.Dir != "recv" {
			continue
		}
		m := parse(t, l.Msg)
		if m.ID == 1 {
			f.initialize = l.Msg
		}
		if m.Result.Thread != nil {
			f.thread = writtenResponseID(t, l.Msg, 2)
			break
		}
	}
	for _, l := range replay(t, "usage") {
		var m struct{ Result map[string]json.RawMessage }
		if err := json.Unmarshal(l.Msg, &m); err != nil {
			t.Fatal(err)
		}
		if l.Dir == "recv" && m.Result["rateLimits"] != nil {
			f.limits = l.Msg
			break
		}
	}
	for _, l := range replay(t, "steer") {
		m := parse(t, l.Msg)
		if l.Dir == "send" && m.Method == "turn/start" {
			f.text = m.Params["input"].([]any)[0].(map[string]any)["text"].(string)
		}
		if l.Dir != "recv" {
			continue
		}
		switch {
		case m.ID == 3:
			f.turnReply = l.Msg
		case m.ID == 4:
			f.steerReply = l.Msg
		case m.Method == "turn/started":
			f.turnStarted = l.Msg
		case m.Method == "turn/completed":
			f.completed = l.Msg
		case m.Method == RateLimitsUpdated:
			f.notification = l.Msg
		case m.Method == "item/started" && f.user == nil:
			var p params
			json.Unmarshal(l.Msg, &struct{ Params *params }{&p})
			if p.Item.Type == "userMessage" {
				f.user = l.Msg
			}
		}
	}
	for _, b := range [][]byte{f.initialize, f.thread, f.limits, f.notification, f.turnReply, f.turnStarted, f.user, f.completed, f.steerReply} {
		if b == nil {
			t.Fatal("missing genuine confined recovery capture")
		}
	}
	// The two captures have different scrubbed thread identities. Correlate
	// only the three native notifications to the confined handshake's thread.
	thread := parse(t, f.thread).Result.Thread.ID
	for _, b := range []*[]byte{&f.turnStarted, &f.user, &f.completed} {
		var m map[string]json.RawMessage
		var p map[string]json.RawMessage
		json.Unmarshal(*b, &m)
		json.Unmarshal(m["params"], &p)
		p["threadId"], _ = json.Marshal(thread)
		m["params"], _ = json.Marshal(p)
		*b, _ = json.Marshal(m)
	}
	return f
}

func writtenResponseID(t *testing.T, b []byte, id int) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["id"], _ = json.Marshal(id)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestConfinedWrittenSteerReplay(t *testing.T) {
	for _, earlyNotification := range []bool{false, true} {
		for _, boundary := range []string{"retained", "unread", "absent"} {
			t.Run(fmt.Sprintf("earlyNotification=%v/laterReply=%s", earlyNotification, boundary), func(t *testing.T) {
				f := readConfinedWrittenCapture(t)
				spec := agent.Spec{Model: confinedModel, Confine: &agent.Confinement{}}
				opts := Options{confinedInstructions: "current trusted instructions"}
				live := NewCodec(spec, opts).(*codec)
				live.Open()
				var retained [][]byte
				receive := func(b []byte) agent.Actions {
					retained = append(retained, b)
					return live.Decode(agent.Output, b)
				}
				receive(f.initialize)
				injectionID := 4
				if earlyNotification {
					receive(f.notification)
					injectionID++
				}
				injection := receive(f.thread).Write[0]
				if parse(t, injection).ID != injectionID {
					t.Fatal("unexpected live instruction ID")
				}
				receive(writtenResponseID(t, f.limits, 3))
				if earlyNotification {
					receive(writtenResponseID(t, f.limits, 4))
				}
				ack := instructionAck(t, injectionID)
				receive(ack)
				a, err := live.Input(agent.Input{ID: "seed", Text: f.text})
				if err != nil || len(a.Write) != 1 {
					t.Fatal(a, err)
				}
				receive(writtenResponseID(t, f.turnReply, parse(t, a.Write[0]).ID))
				receive(f.turnStarted)
				receive(f.user)
				if !live.ready || !live.running || !live.started || len(live.sent) != 0 {
					t.Fatal("capture did not establish an acknowledged running turn")
				}
				db := newWrittenFixture(t)
				var requests []int
				for _, id := range []string{"7", "8"} {
					in := agent.Input{ID: id, Text: "original @input\n" + id}
					a, err := live.Input(in)
					if err != nil || len(a.InputCommands[id]) != 1 {
						t.Fatal(a, err)
					}
					requests = append(requests, parse(t, a.Write[0]).ID)
					db.save(in, a)
				}
				later := receive(f.notification)
				laterID := parse(t, later.Write[0]).ID
				laterReply := writtenResponseID(t, f.limits, laterID)
				if boundary == "retained" {
					receive(laterReply)
				}
				ins := db.reopen()
				c := NewCodec(spec, opts).(*codec)
				if err := c.PrepareWrittenInputs(ins); err != nil {
					t.Fatal(err)
				}
				readyCount := 0
				for _, b := range retained {
					a := c.Decode(agent.Output, b)
					if bytes.Equal(b, f.thread) && (len(a.Write) != 1 || !bytes.Equal(a.Write[0], injection)) {
						t.Error("replay renumbered trusted injection")
					}
					if bytes.Equal(b, f.notification) && c.running && (len(a.Write) != 1 || parse(t, a.Write[0]).ID != laterID) {
						t.Error("notification reused a pinned steer or changed the live request ID")
					}
					for _, e := range a.Events {
						if e.Kind == agent.SessionReady {
							readyCount++
							if !bytes.Equal(b, ack) {
								t.Error("unrelated response opened instructions gate")
							}
						}
						if e.Kind == agent.SessionEnded {
							t.Error("retained response closed healthy confined session")
						}
					}
				}
				if readyCount != 1 || !c.ready || c.closed || !c.running || c.pendingReady != nil {
					t.Errorf("original ack failed to restore gate: readyEvents=%d ready=%v closed=%v running=%v pending=%v", readyCount, c.ready, c.closed, c.running, c.pendingReady != nil)
				}
				if a, err := c.RestoreWrittenInputs(ins); err != nil || len(a.Write) != 0 {
					t.Errorf("confined restoration failed: %+v %v", a, err)
				}
				if boundary == "unread" {
					for _, e := range c.Decode(agent.Output, laterReply).Events {
						if e.Kind == agent.SessionReady || e.Kind == agent.SessionEnded {
							t.Error("unread limits response changed instruction authority")
						}
					}
				}
				for range 2 {
					if a := c.Tick(time.Now().Add(time.Hour)); len(a.Write) != 0 || len(a.Events) != 0 {
						t.Error("running reconnect repeated injection/input or expired steer")
					}
				}
				if boundary == "absent" {
					for _, fault := range []string{"missing ack", "wrong ID", "wrong result"} {
						t.Run(fault, func(t *testing.T) {
							negative := NewCodec(spec, opts).(*codec)
							if err := negative.PrepareWrittenInputs(ins); err != nil {
								t.Fatal(err)
							}
							// Replay only the genuine pre-ACK prefix. Later limits
							// evidence cannot stand in for the missing instruction ACK.
							for _, b := range retained {
								if bytes.Equal(b, ack) {
									break
								}
								negative.Decode(agent.Output, b)
							}
							negative.Decode(agent.Output, laterReply)
							if fault == "wrong ID" {
								negative.Decode(agent.Output, instructionAck(t, laterID+1))
							}
							if fault == "wrong result" {
								// A real nonempty result, correlated to the gate only
								// as an invalid-envelope control, must fail closed.
								a := negative.Decode(agent.Output, writtenResponseID(t, f.limits, injectionID))
								if !negative.closed || len(a.Events) != 1 || a.Events[0].Reason != agent.BlockedAtStart {
									t.Fatal("invalid gate result did not fail closed", a)
								}
							}
							if negative.ready || negative.running {
								t.Fatal("unrelated evidence authorized a confined turn")
							}
							if fault != "wrong result" {
								a := negative.Decode(agent.Output, ack)
								if !negative.ready || negative.closed || len(a.Events) != 1 || a.Events[0].Kind != agent.SessionReady {
									t.Fatal("own genuine ACK failed to release gate", a)
								}
							}
						})
					}
				}
				if t.Failed() {
					return
				}
				// Refusal is a decoded transition, never a fabricated wire error.
				var refused agent.Actions
				delete(c.requests, requests[0])
				c.inputSteerFailed(&refused, requests[0])
				accepted := c.Decode(agent.Output, writtenResponseID(t, f.steerReply, requests[1]))
				if len(accepted.Events) != 1 || accepted.Events[0].Input != "8" {
					t.Fatal("accepted sibling lost acknowledgement", accepted)
				}
				fallback := c.Decode(agent.Output, f.completed)
				if !reflect.DeepEqual(fallback.Inputs, []string{"7"}) || len(fallback.Write) != 1 || parse(t, fallback.Write[0]).Params["input"].([]any)[0].(map[string]any)["text"] != c.inputText(ins[0].Text) {
					t.Fatal("confined fallback changed original identity/text", fallback)
				}
				if a := c.Tick(time.Now()); len(a.Write) != 0 || len(a.Events) != 0 {
					t.Fatal("accepted sibling or fallback repeated", a)
				}
			})
		}
	}
}
