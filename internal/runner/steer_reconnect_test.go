package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

type steerCapture struct {
	before          [][]byte
	command, reply  []byte
	completed, user []byte
	rateLimits      []byte
	text            string
}

func capturedSteer(t *testing.T) steerCapture {
	t.Helper()
	f, err := os.Open("../agent/codex/testdata/0.163.0/steer/wire.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var capture steerCapture
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 4096), 4<<20)
	for s.Scan() {
		var row struct {
			Dir string
			Msg json.RawMessage
		}
		var m struct {
			ID     int
			Method string
			Params struct {
				Input []struct{ Text string }
				Item  struct{ Type string }
			}
		}
		if err := json.Unmarshal(s.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(row.Msg, &m); err != nil {
			t.Fatal(err)
		}
		if row.Dir == "send" && m.Method == "turn/steer" {
			capture.command, capture.text = row.Msg, m.Params.Input[0].Text
		}
		if row.Dir != "recv" {
			continue
		}
		if capture.command == nil {
			capture.before = append(capture.before, row.Msg)
			continue
		}
		if m.ID == 4 {
			capture.reply = row.Msg
		}
		if m.Method == "account/rateLimits/updated" {
			capture.rateLimits = row.Msg
		}
		if m.Method == "turn/completed" {
			capture.completed = row.Msg
		}
		if m.Method == "item/started" && m.Params.Item.Type == "userMessage" {
			capture.user = row.Msg
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	if len(capture.before) == 0 || capture.reply == nil || capture.completed == nil || capture.user == nil || capture.rateLimits == nil {
		t.Fatal("incomplete steer capture")
	}
	return capture
}

// Only the request ID is relocated to the actual codec-produced write. The
// provider's accepted response and notification bodies remain captured bytes.
func steerReplyID(t *testing.T, reply, command []byte) []byte {
	t.Helper()
	var sent struct{ ID json.RawMessage }
	var response map[string]json.RawMessage
	if err := json.Unmarshal(command, &sent); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(reply, &response); err != nil {
		t.Fatal(err)
	}
	response["id"] = sent.ID
	b, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func commitSteerRead(t *testing.T, x *reader) batch {
	t.Helper()
	b := x.r.read(x.lv)
	if b.err != nil {
		t.Fatal(b.err)
	}
	if _, err := x.r.commit(x.lv, b); err != nil {
		t.Fatal(err)
	}
	x.lv.offset, x.lv.files = b.offset, b.files
	return b
}

func rebuildSteer(t *testing.T, x *reader) {
	t.Helper()
	x.lv = x.load(codex.NewCodec(agent.Spec{}, codex.Options{}))
	if err := x.r.Store.DB.QueryRow(`SELECT last_seq FROM sessions WHERE id=1`).Scan(&x.lv.seq); err != nil {
		t.Fatal(err)
	}
	x.r.warm(x.lv)
	if x.lv.readErr != nil {
		t.Fatal(x.lv.readErr)
	}
	x.r.handOverWritten(x.lv)
}

func TestAcceptedSteerDurableReconnect(t *testing.T) {
	for _, boundary := range []string{"before reply", "decoded", "committed", "retained ACK", "ACK commit failure", "notification then retained reply", "notification then unread reply", "notification without reply"} {
		t.Run(boundary, func(t *testing.T) {
			capture := capturedSteer(t)
			x := storedReader(t, codex.NewCodec(agent.Spec{}, codex.Options{}))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), capture.before...)
			commitSteerRead(t, x)
			data, _ := json.Marshal(map[string]string{"text": capture.text})
			if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(7,1,?)`, string(data)); err != nil {
				t.Fatal(err)
			}
			a, err := x.lv.codec.Input(agent.Input{ID: "7", Text: capture.text})
			if err != nil || len(a.Write) != 1 || len(a.InputCommands["7"]) != 1 {
				t.Fatalf("steer: %+v %v", a, err)
			}
			if err := x.r.markWrittenActions(x.lv, a); err != nil {
				t.Fatal(err)
			}
			if boundary == "notification then retained reply" || boundary == "notification then unread reply" || boundary == "notification without reply" {
				x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), capture.rateLimits)
				x.commitStep() // retain the notification before the steer response
			}
			if boundary != "notification without reply" {
				x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), steerReplyID(t, capture.reply, a.Write[0]))
			}
			switch boundary {
			case "decoded":
				if b := x.r.read(x.lv); b.err != nil {
					t.Fatal(b.err)
				}
			case "committed":
				commitSteerRead(t, x)
			case "retained ACK", "ACK commit failure", "notification then retained reply":
				x.commitStep() // retain bytes; deliberately leave the pending ACK uncommitted
			}
			if boundary == "ACK commit failure" {
				if _, err := x.r.Store.DB.Exec(`CREATE TRIGGER reject_steer_ack BEFORE DELETE ON pending_inputs BEGIN SELECT RAISE(ABORT,'injected ACK failure'); END`); err != nil {
					t.Fatal(err)
				}
				rebuildSteer(t, x)
				var n int
				if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=7`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if x.lv.readErr == nil || !x.lv.warmPending || n != 1 {
					t.Fatalf("failed ACK lost its fence: error=%v warm=%v pending=%d", x.lv.readErr, x.lv.warmPending, n)
				}
				if _, err := x.r.Store.DB.Exec(`DROP TRIGGER reject_steer_ack`); err != nil {
					t.Fatal(err)
				}
			}
			replyPending := boundary == "notification without reply"
			for range 2 {
				rebuildSteer(t, x)
				if x.lv.readErr != nil {
					t.Fatal(x.lv.readErr)
				}
				if replyPending {
					var n int
					if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=7`).Scan(&n); err != nil || n != 1 {
						t.Fatalf("uncertain steer lost: pending=%d err=%v", n, err)
					}
					if a := x.lv.codec.Tick(time.Now().Add(time.Hour)); len(a.Inputs) != 0 || len(a.Events) != 0 {
						t.Fatalf("uncertain steer retried/expired: %+v", a)
					}
					x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), steerReplyID(t, capture.reply, a.Write[0]))
					replyPending = false
				}
				b := commitSteerRead(t, x)
				for _, a := range b.actions {
					if len(a.Inputs) > 0 {
						t.Fatalf("accepted steer resubmitted: %+v", a)
					}
				}
				if a := x.lv.codec.Tick(time.Now().Add(time.Minute)); len(a.Inputs) > 0 || len(a.Events) > 0 {
					t.Fatalf("accepted steer expired/retried: %+v", a)
				}
			}
			x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), capture.completed)
			commitSteerRead(t, x)
			var n int
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=?`, strconv.Itoa(7)).Scan(&n); err != nil || n != 0 {
				t.Fatalf("accepted pending row=%d err=%v", n, err)
			}
		})
	}
}

// Keep the native completion before the rejection, in its captured order. The
// runner has not read completion when it records the steer's durable intent.
func capturedRejectedSteer(t *testing.T) steerCapture {
	t.Helper()
	f, err := os.Open("../agent/codex/testdata/0.163.0/steer_rejected/wire.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var capture steerCapture
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 4<<20)
	for scan.Scan() {
		var row struct {
			Dir string
			Msg json.RawMessage
		}
		var m struct {
			ID     int
			Method string
			Error  *struct {
				Code    int
				Message string
			}
			Params struct{ Input []struct{ Text string } }
		}
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(row.Msg, &m); err != nil {
			t.Fatal(err)
		}
		if row.Dir == "send" && m.Method == "turn/steer" {
			capture.command, capture.text = row.Msg, m.Params.Input[0].Text
		}
		if row.Dir != "recv" {
			continue
		}
		if m.Method == "turn/completed" {
			capture.completed = row.Msg
			continue
		}
		if m.Error != nil {
			if m.Error.Code != -32600 || m.Error.Message != "no active turn to steer" {
				t.Fatalf("unexpected capture error: %s", row.Msg)
			}
			capture.reply = row.Msg
		} else if capture.completed == nil {
			capture.before = append(capture.before, row.Msg)
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if len(capture.before) == 0 || capture.command == nil || capture.completed == nil || capture.reply == nil {
		t.Fatal("incomplete rejected-steer capture")
	}
	return capture
}

func TestRejectedSteerCapturedDurableReconnect(t *testing.T) {
	for _, boundary := range []string{"unread rejection", "decoded rejection", "retained rejection"} {
		t.Run(boundary, func(t *testing.T) {
			capture := capturedRejectedSteer(t)
			x := storedReader(t, codex.NewCodec(agent.Spec{}, codex.Options{}))
			x.r.Machine = &session.Machine{Store: x.r.Store}
			x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), capture.before...)
			commitSteerRead(t, x)
			data, _ := json.Marshal(map[string]string{"text": capture.text})
			if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(7,1,?)`, string(data)); err != nil {
				t.Fatal(err)
			}
			written, err := x.lv.codec.Input(agent.Input{ID: "7", Text: capture.text})
			if err != nil || len(written.Write) != 1 || len(written.InputCommands["7"]) != 1 {
				t.Fatalf("steer: %+v %v", written, err)
			}
			if err := x.r.markWrittenActions(x.lv, written); err != nil {
				t.Fatal(err)
			}
			x.appendTo(filepath.Join(x.lv.dir, host.EventsFile), capture.completed, steerReplyID(t, capture.reply, written.Write[0]))
			if boundary != "unread rejection" {
				var b batch
				if boundary == "retained rejection" {
					b = x.commitStep()
				} else {
					b = x.r.read(x.lv)
				}
				if b.err != nil {
					t.Fatal(b.err)
				}
				var inputs []string
				for _, a := range b.actions {
					inputs = append(inputs, a.Inputs...)
				}
				if !reflect.DeepEqual(inputs, []string{"7"}) {
					t.Fatalf("live refusal did not produce exactly one fallback: %v", inputs)
				}
				// Crash before any fallback action reaches act or the holder.
			}
			var dbPath string
			if err := x.r.Store.DB.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&dbPath); err != nil {
				t.Fatal(err)
			}
			root := filepath.Dir(filepath.Dir(dbPath))
			reopen := func() {
				t.Helper()
				if err := x.r.Store.Close(); err != nil {
					t.Fatal(err)
				}
				st, err := store.Open(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				x.r.Store = st
				x.r.Machine.Store = st
			}
			t.Cleanup(func() { x.r.Store.Close() })
			reopen()
			rebuildSteer(t, x)
			if x.lv.readErr != nil {
				t.Fatal(x.lv.readErr)
			}
			b := commitSteerRead(t, x)
			var fallbacks []agent.Actions
			for _, a := range b.actions {
				if len(a.Inputs) > 0 {
					fallbacks = append(fallbacks, a)
				}
			}
			if a := x.lv.codec.Tick(time.Now()); len(a.Inputs) > 0 {
				fallbacks = append(fallbacks, a)
			}
			if len(fallbacks) != 1 || !reflect.DeepEqual(fallbacks[0].Inputs, []string{"7"}) || len(fallbacks[0].Write) != 1 {
				t.Fatalf("fallback after reconnect: %+v", fallbacks)
			}
			fallback := fallbacks[0]
			var command struct {
				Method string
				Params struct{ Input []struct{ Text string } }
			}
			if err := json.Unmarshal(fallback.Write[0], &command); err != nil {
				t.Fatal(err)
			}
			if command.Method != "turn/start" || len(command.Params.Input) != 1 || command.Params.Input[0].Text != capture.text {
				t.Fatalf("changed fallback: %s", fallback.Write[0])
			}
			if err := x.r.markWrittenActions(x.lv, fallback); err != nil {
				t.Fatal(err)
			}
			var stale int
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=7 AND written=2 AND written_command IS NULL`).Scan(&stale); err != nil || stale != 1 {
				t.Fatalf("fallback retained rejected command: rows=%d error=%v", stale, err)
			}
			reopen()
			rebuildSteer(t, x)
			if x.lv.readErr != nil {
				t.Fatal(x.lv.readErr)
			}
			for range 2 {
				b := commitSteerRead(t, x)
				for _, a := range b.actions {
					if len(a.Inputs) > 0 {
						t.Fatalf("fallback repeated after second restart: %+v", a)
					}
				}
				if a := x.lv.codec.Tick(time.Now()); len(a.Inputs) > 0 {
					t.Fatalf("fallback repeated on tick: %+v", a)
				}
			}
		})
	}
}
