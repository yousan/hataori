package runner

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/session"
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
