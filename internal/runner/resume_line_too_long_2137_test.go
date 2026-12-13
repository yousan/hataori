package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/session"
)

// codexInitializeAnswer is the captured app-server answer to initialize.
func codexInitializeAnswer(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../agent/codex/testdata/0.163.0/resume/wire.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(b, []byte("\n")) {
		var row struct {
			Dir string          `json:"dir"`
			Msg json.RawMessage `json:"msg"`
		}
		var msg struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(line, &row) == nil && row.Dir == "recv" && json.Unmarshal(row.Msg, &msg) == nil && msg.ID == 1 && msg.Result != nil {
			var v any
			json.Unmarshal(row.Msg, &v)
			out, _ := json.Marshal(v)
			return out
		}
	}
	t.Fatal("missing captured initialize answer")
	return nil
}

// A session resuming its conversation whose agent's answer to that is one
// line over the read bound is replaced by a new session in the same
// workspace, given the input, as one whose agent no longer has the
// conversation; once (#2137). A session starting a new thread, with the same
// line, only ends, as before (#1831). The oversize line is synthetic: an
// answer to thread/resume whose thread holds a turn of 64 MiB; the line
// before it is the captured answer to initialize.
func TestResumeAnswerTooLongStartsANewSession(t *testing.T) {
	ad, err := codex.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, nativeID := codexThreadResponse(t, "resume")
	initialize := codexInitializeAnswer(t)
	for _, resume := range []bool{true, false} {
		t.Run(map[bool]string{true: "resume", false: "new thread"}[resume], func(t *testing.T) {
			x := storedReader(t, nil)
			r := x.r
			r.Machine = &session.Machine{Store: r.Store}
			r.Root = t.TempDir()
			r.StartTimeout = time.Hour
			workspace := t.TempDir()
			spec := agent.Spec{StateDir: x.lv.dir, Dir: workspace}
			if resume {
				spec.ResumeID = nativeID
			}
			x.lv.codec, x.lv.spec = ad.NewCodec(spec), spec
			x.lv.codec.Open() // this runner opened the agent: its first input waits for the thread
			fi, _ := json.Marshal(firstInput{Principal: "owner", Key: "m2", Text: "the input after the long conversation"})
			if _, err := r.Store.DB.Exec(`UPDATE sessions SET state='creating', first_input=?, agent_session_id=?, created_at=? WHERE id=1`, string(fi), nativeID, time.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Store.DB.Exec(`UPDATE threads SET state='creating' WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			var launched []int64
			r.point = func(point string) {
				if point == "after cannot resume" {
					launched = append(launched, 0)
				}
				if point == "after replace" {
					runtime.Goexit() // the replacement's launch is not this test's: it stops before it starts an agent
				}
			}
			turn := bytes.Repeat([]byte("x"), 64<<20)
			long := append([]byte(`{"id":2,"result":{"thread":{"id":"`+nativeID+`","turns":[{"id":"t","items":[{"text":"`), turn...)
			long = append(long, []byte(`"}]}]}}}`)...)
			var events bytes.Buffer
			events.Write(initialize)
			events.WriteByte('\n')
			events.Write(long)
			events.WriteByte('\n')
			if err := os.WriteFile(filepath.Join(x.lv.dir, host.EventsFile), events.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			src := &countedSourceRead{Session: &machineio.Local{Dir: x.lv.dir}}
			x.lv.io, x.lv.sources = src, map[string]machineio.Source{}

			following := true
			for range 12 { // the first step reads the answer to initialize
				following = x.r.step(x.lv)
			}
			read := src.bytes
			for range 5 {
				if x.r.step(x.lv) {
					following = true
				}
			}
			if src.bytes != read {
				t.Errorf("5 more steps read %d more bytes", src.bytes-read)
			}
			if !x.lv.lineTooLong {
				t.Fatalf("the oversize line was not met: read error %v", x.lv.readErr)
			}
			if following {
				t.Error("the session is still followed after an oversize line")
			}
			var state, ioError string
			if err := r.Store.DB.QueryRow(`SELECT state, io_error FROM sessions WHERE id=1`).Scan(&state, &ioError); err != nil {
				t.Fatal(err)
			}
			if state != "failed" || !strings.Contains(ioError, "line exceeding the 64 MiB") {
				t.Errorf("old session: state=%s io_error=%q", state, ioError)
			}
			var sessions int
			r.Store.DB.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions)
			var replaced []string
			rows, err := r.Store.DB.Query(`SELECT data FROM events WHERE kind='session_replaced'`)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var d string
				rows.Scan(&d)
				replaced = append(replaced, d)
			}
			rows.Close()
			var reason string
			r.Store.DB.QueryRow(`SELECT coalesce(json_extract(data, '$.reason'), '') FROM events WHERE kind='state' AND json_extract(data, '$.session')=1 AND json_extract(data, '$.to')='failed'`).Scan(&reason)
			if !resume {
				// Nothing says what the line is: the session only ends.
				if sessions != 1 || len(replaced) != 0 || len(launched) != 0 || reason == string(agent.CannotResume) {
					t.Fatalf("new thread: sessions=%d replaced=%v launched=%d reason=%q", sessions, replaced, len(launched), reason)
				}
				return
			}
			if sessions != 2 || len(replaced) != 1 || len(launched) != 1 {
				t.Fatalf("sessions=%d replaced=%v launched=%d", sessions, replaced, len(launched))
			}
			if reason != string(agent.CannotResume) {
				t.Errorf("old session failed for %q", reason)
			}
			var next firstInput
			var nextState, nfi string
			if err := r.Store.DB.QueryRow(`SELECT state, first_input FROM sessions WHERE id=2 AND thread_id=1`).Scan(&nextState, &nfi); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(nfi), &next); err != nil {
				t.Fatal(err)
			}
			if nextState != "creating" || next.Dir != workspace || next.Text != "the input after the long conversation" || next.Sent || next.Written {
				t.Errorf("new session: state=%s first input %+v", nextState, next)
			}
			// The input was never written to the old agent: the old session
			// never reported its thread, nor started a turn.
			var other int
			r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE json_extract(data, '$.session')=1
				AND (kind='turn_started' OR kind='state' AND json_extract(data, '$.to')!='failed')`).Scan(&other)
			if other != 0 {
				t.Errorf("old session has %d turn or other state events", other)
			}
		})
	}
}
