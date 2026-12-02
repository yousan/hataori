package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/store"
)

// These regressions exercise decoded state transitions, not rejected-response
// parsing: no rejected turn/steer wire capture exists. The pending rows use the
// real schema and survive database close/reopen; retained replies are replayed
// through inputSteerFailed/inputSteerAccepted, as in #1366's original evidence.
// Runner tests separately exercise the actual persistence and captured ACK path.
type writtenFixture struct {
	t    *testing.T
	root string
	st   *store.Store
}

func newWrittenFixture(t *testing.T) *writtenFixture {
	t.Helper()
	f := &writtenFixture{t: t, root: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(f.root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	f.open()
	t.Cleanup(func() { f.st.Close() })
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','t','owner','running',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'codex','running',0,0)`,
	} {
		if _, err := f.st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *writtenFixture) open() {
	f.t.Helper()
	var err error
	f.st, err = store.Open(context.Background(), f.root)
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *writtenFixture) save(in agent.Input, a agent.Actions) {
	f.t.Helper()
	data, _ := json.Marshal(map[string]string{"text": in.Text})
	var command *string
	if b := a.InputCommands[in.ID]; len(b) > 0 {
		raw, _ := json.Marshal(b)
		s := string(raw)
		command = &s
	}
	if _, err := f.st.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data,written,written_command) VALUES(?,1,?,2,?) ON CONFLICT(id) DO UPDATE SET written=2,written_command=excluded.written_command`, in.ID, string(data), command); err != nil {
		f.t.Fatal(err)
	}
}

func (f *writtenFixture) reopen() []agent.Input {
	f.t.Helper()
	if err := f.st.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
	rows, err := f.st.DB.Query(`SELECT id,data,written_command FROM pending_inputs WHERE session_id=1 AND written!=0 ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var ins []agent.Input
	for rows.Next() {
		var id int64
		var data string
		var command *string
		if err := rows.Scan(&id, &data, &command); err != nil {
			f.t.Fatal(err)
		}
		var payload struct{ Text string }
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			f.t.Fatal(err)
		}
		in := agent.Input{ID: strconv.FormatInt(id, 10), Text: payload.Text, Written: true}
		if command != nil {
			if err := json.Unmarshal([]byte(*command), &in.Command); err != nil {
				f.t.Fatal(err)
			}
		}
		ins = append(ins, in)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return ins
}

func writtenCodec(running bool) *codec {
	c := NewCodec(agent.Spec{}, Options{}).(*codec)
	c.ready, c.running, c.started = true, running, running
	c.session = "thread"
	if running {
		c.turnID, c.nativeTurn = "original", "original"
	}
	return c
}

func TestRejectedSteerDurableReconnect(t *testing.T) {
	f := newWrittenFixture(t)
	c := writtenCodec(true)
	in := agent.Input{ID: "7", Text: "original @input\nwith exact text"}
	written, err := c.Input(in)
	if err != nil || len(written.Inputs) != 1 {
		t.Fatal(written, err)
	}
	request := c.sent[0].request
	f.save(in, written)
	var rejected agent.Actions
	c.inputSteerFailed(&rejected, request)
	if len(rejected.Inputs) != 0 {
		t.Fatal("fallback bypassed running turn")
	}
	ins := f.reopen()
	recovered := writtenCodec(true)
	if err := recovered.PrepareWrittenInputs(ins); err != nil {
		t.Fatal(err)
	}
	// Retained rejection replay: decoded transition only, no invented payload.
	recovered.inputSteerFailed(&rejected, request)
	if a, err := recovered.RestoreWrittenInputs(ins); err != nil || len(a.Write) != 0 {
		t.Fatal(a, err)
	}
	if a := recovered.Tick(time.Now().Add(time.Minute)); len(a.Events) != 0 || len(a.Inputs) != 0 {
		t.Fatalf("rejection expired or bypassed native turn: %+v", a)
	}
	var fallback agent.Actions
	recovered.turnCompleted(&fallback, params{Turn: wireTurn{ID: "original", Status: "completed"}})
	if !reflect.DeepEqual(fallback.Inputs, []string{in.ID}) || len(fallback.Write) != 1 {
		t.Fatalf("lost rejected input after durable reconnect: %+v", fallback)
	}
	var command struct {
		Method string
		Params struct{ Input []struct{ Text string } }
	}
	if err := json.Unmarshal(fallback.Write[0], &command); err != nil {
		t.Fatal(err)
	}
	if command.Method != "turn/start" || len(command.Params.Input) != 1 || command.Params.Input[0].Text != in.Text {
		t.Fatalf("changed fallback identity/text: %+v", command)
	}
	if a := recovered.Tick(time.Now()); len(a.Inputs) != 0 {
		t.Fatal("fallback repeated on tick")
	}
	f.save(in, fallback) // replacement write clears the old rejected command
	ins = f.reopen()
	if len(ins) != 1 || len(ins[0].Command) != 0 || ins[0].Text != in.Text {
		t.Fatalf("stale rejected correlation survived fallback write: %+v", ins)
	}
	again := writtenCodec(true)
	if a, err := again.Input(ins[0]); err != nil || len(a.Write) != 0 {
		t.Fatalf("fallback resubmitted after second restart: %+v %v", a, err)
	}
	var ack agent.Actions
	again.started = false
	again.reportStart(&ack, agent.ByCaller, 0)
	if len(ack.Events) != 1 || ack.Events[0].Input != in.ID {
		t.Fatalf("wrong acknowledgement: %+v", ack)
	}
	var end agent.Actions
	again.turnCompleted(&end, params{Turn: wireTurn{ID: "original", Status: "completed"}})
	if len(end.Inputs) != 0 {
		t.Fatal("acknowledged input resubmitted")
	}
	if a := again.Tick(time.Now().Add(time.Hour)); len(a.Inputs) != 0 || len(a.Events) != 0 {
		t.Fatalf("input resurrected: %+v", a)
	}
}

func TestWrittenSteerRecoveryKeepsSiblingOrder(t *testing.T) {
	for _, refused := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}} {
		for _, order := range [][2]int{{0, 1}, {1, 0}} {
			for _, repliesBeforeRestart := range []int{1, 2} {
				t.Run(fmt.Sprintf("refused=%v/order=%v/replayed=%d", refused, order, repliesBeforeRestart), func(t *testing.T) {
					f := newWrittenFixture(t)
					c := writtenCodec(true)
					var ids [2]int
					for i, id := range []string{"7", "8"} {
						in := agent.Input{ID: id, Text: "original " + id}
						a, err := c.Input(in)
						if err != nil {
							t.Fatal(err)
						}
						ids[i] = c.sent[i].request
						f.save(in, a)
					}
					for _, i := range order[:repliesBeforeRestart] {
						var reply agent.Actions
						delete(c.requests, ids[i])
						if refused[i] {
							c.inputSteerFailed(&reply, ids[i])
						} else {
							c.inputSteerAccepted(&reply, ids[i])
						}
					}
					// Crash after native completion was observed, before any
					// produced fallback action reaches the holder.
					var completed agent.Actions
					c.turnCompleted(&completed, params{Turn: wireTurn{ID: "original", Status: "completed"}})
					ins := f.reopen()
					c = writtenCodec(false) // native completion preceded restart
					if err := c.PrepareWrittenInputs(ins); err != nil {
						t.Fatal(err)
					}
					reply := func(i int) agent.Actions {
						var a agent.Actions
						delete(c.requests, ids[i])
						if refused[i] {
							c.inputSteerFailed(&a, ids[i])
						} else {
							c.inputSteerAccepted(&a, ids[i])
						}
						return a
					}
					for _, i := range order[:repliesBeforeRestart] {
						reply(i)
					}
					a, err := c.RestoreWrittenInputs(ins)
					if err != nil || len(a.Write) != 0 {
						t.Fatal(a, err)
					}
					taken := map[string]int{}
					record := func(a agent.Actions) {
						for _, e := range a.Events {
							if e.Kind == agent.InputTaken || e.Kind == agent.TurnStarted && e.Input != "" {
								taken[e.Input]++
							}
						}
					}
					record(a)
					// C arrived later and must remain behind refused siblings.
					c.queue = append(c.queue, agent.Input{ID: "9", Text: "later C", IdleOnly: true})
					if repliesBeforeRestart == 1 {
						if a := c.Tick(time.Now()); len(a.Inputs) != 0 {
							t.Fatal("fallback preceded unresolved sibling")
						}
						record(reply(order[1]))
					}
					var got []string
					for turn := 0; turn < 3; turn++ {
						a := c.Tick(time.Now())
						got = append(got, a.Inputs...)
						record(a)
						if len(a.Inputs) == 0 {
							break
						}
						// Acknowledge one requested fallback before the next turn.
						var ack agent.Actions
						c.started = false
						c.reportStart(&ack, agent.ByCaller, 0)
						record(ack)
						c.running, c.started = false, false
					}
					var want []string
					for i, id := range []string{"7", "8"} {
						if refused[i] {
							want = append(want, id)
						}
						if taken[id] != 1 {
							t.Errorf("%s acknowledged %d times", id, taken[id])
						}
					}
					want = append(want, "9")
					if !reflect.DeepEqual(got, want) || taken["9"] != 1 {
						t.Fatalf("fallbacks=%v want=%v acknowledgements=%v", got, want, taken)
					}
					if a := c.Tick(time.Now().Add(time.Hour)); len(a.Events) != 0 || len(a.Inputs) != 0 {
						t.Fatalf("resurrected inputs: %+v", a)
					}
				})
			}
		}
	}
}

func TestWrittenSteerRecoveryRequiresExactEvidence(t *testing.T) {
	for _, fault := range []string{"unknown reply", "changed text", "changed request", "changed thread", "conflicting replies", "missing sibling", "duplicate request", "matching text"} {
		t.Run(fault, func(t *testing.T) {
			original := writtenCodec(true)
			in := agent.Input{ID: "7", Text: "original input"}
			a, err := original.Input(in)
			if err != nil {
				t.Fatal(err)
			}
			request := original.sent[0].request
			in.Written, in.Command = true, a.InputCommands[in.ID]
			recovered := writtenCodec(true)
			ins := []agent.Input{in}
			if fault == "duplicate request" {
				ins = append(ins, in)
			}
			err = recovered.PrepareWrittenInputs(ins)
			if fault == "duplicate request" {
				if err == nil {
					t.Fatal("duplicate request admitted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var ignored agent.Actions
			switch fault {
			case "changed text":
				ins[0].Text = "different input"
			case "changed request":
				var command map[string]any
				json.Unmarshal(ins[0].Command[0], &command)
				command["id"] = request + 1
				ins[0].Command[0], _ = json.Marshal(command)
			case "changed thread":
				recovered.session = "another-thread"
			case "conflicting replies":
				recovered.inputSteerFailed(&ignored, request)
				recovered.inputSteerAccepted(&ignored, request)
			case "missing sibling":
				ins = nil
			}
			a, err = recovered.RestoreWrittenInputs(ins)
			if fault != "unknown reply" && fault != "matching text" {
				if err == nil || len(a.Write) != 0 || len(a.Events) != 0 || len(recovered.sent) != 0 || len(recovered.queue) != 0 {
					t.Fatalf("changed evidence produced effects: %+v %v", a, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if fault == "matching text" {
				var p params
				p.Item.Content = append(p.Item.Content, struct {
					Text string `json:"text"`
				}{Text: in.Text})
				recovered.matchWrittenSteer(&a, p)
				if len(a.Events) != 0 {
					t.Fatal("equal text acknowledged an uncertain request")
				}
			}
			recovered.running, recovered.started = false, false
			if a := recovered.Tick(time.Now().Add(time.Hour)); len(a.Inputs) != 0 || len(a.Events) != 0 {
				t.Fatalf("uncertain request retried or expired: %+v", a)
			}
		})
	}
}
