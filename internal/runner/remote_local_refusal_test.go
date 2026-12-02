package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/machineio"
	"github.com/yousan/hataori/internal/workerproto"
)

// Snapshot the whole machine, including the unrelated session. A local refusal
// must not change any catch-up acknowledgement or open/close a pause interval.
func remoteAvailabilitySnapshot(t *testing.T, f *fixture) string {
	t.Helper()
	var out strings.Builder
	for _, query := range []string{
		`SELECT json_array(state,token,first_failure,reason,epoch) FROM machine_availability WHERE machine='build'`,
		`SELECT json_group_array(json_array(session_id,token)) FROM (SELECT * FROM machine_catchup ORDER BY session_id)`,
		`SELECT json_group_array(json_array(id,session_id,began_at,ended_at)) FROM (SELECT * FROM session_pauses ORDER BY id)`,
		`SELECT json_group_array(json_array(pos,thread_id,CAST(data AS TEXT))) FROM (SELECT * FROM events WHERE kind='machine_availability' ORDER BY pos)`,
	} {
		var value string
		if err := f.st.DB.QueryRow(query).Scan(&value); err != nil {
			t.Fatal(err)
		}
		out.WriteString(value)
		out.WriteByte('\n')
	}
	return out.String()
}

func TestRemoteLocalRefusalOversizedPreservesMachine(t *testing.T) {
	f, _ := remoteFixture(t, false)
	c := enableFixtureAway(t, f)
	var invalidations atomic.Int64
	m := f.run.Remotes["build"]
	m.Failed = func(error) { invalidations.Add(1); c.connected.Store(false) }
	f.run.Remotes["build"] = m
	seedRemote(t, f, 1, "reply ready")
	seedRemote(t, f, 2, "reply unrelated")
	waitFor(t, "both initial turns", 8*time.Second, f.has("turn_ended", 2))
	c.generation.Add(1)
	waitFor(t, "machine ready", 5*time.Second, func() bool {
		a, err := f.run.MachineAvailability(context.Background(), "build")
		return err == nil && a.State == "ready"
	})
	var acknowledgements int
	if err := f.st.DB.QueryRow(`SELECT count(*) FROM machine_catchup`).Scan(&acknowledgements); err != nil || acknowledgements != 2 {
		t.Fatalf("missing baseline acknowledgements: %d %v", acknowledgements, err)
	}
	before := remoteAvailabilitySnapshot(t, f)
	token := c.generation.Load()
	err := owner(f.core).Send(context.Background(), thread, "oversized", control.Input{Text: strings.Repeat("x", workerproto.MaxChunk+1)}, control.Deliver)
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") {
		t.Fatalf("size refusal: %v", err)
	}
	if after := remoteAvailabilitySnapshot(t, f); after != before {
		t.Errorf("local refusal changed machine state:\nbefore=%safter=%s", before, after)
	}
	if invalidations.Load() != 0 || !c.connected.Load() || c.generation.Load() != token {
		t.Errorf("local refusal invalidated connection: %d", invalidations.Load())
	}
	var failures, writes int
	if err := f.st.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id=1 AND kind='turn_ended' AND json_extract(data,'$.reason')='not delivered'`).Scan(&failures); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DB.QueryRow(`SELECT count(*) FROM session_machine_actions WHERE operation='input'`).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if failures != 1 || writes != 2 {
		t.Fatalf("refusal not local and terminal: failures=%d writes=%d", failures, writes)
	}
	if err := owner(f.core).Send(context.Background(), control.ThreadID(2), "still-ready", control.Input{Text: "reply still available"}, control.Deliver); err != nil {
		t.Fatalf("unrelated session blocked: %v", err)
	}
	waitFor(t, "unrelated follow-up completes", 5*time.Second, f.has("turn_ended", 4))
}

// The fixture speaks the real worker protocol over a disposable local socket;
// its agent is synthetic. No provider output or production data is used.
func TestRemoteLocalRefusalBoundaries(t *testing.T) {
	for _, scenario := range []string{"encode", "input-query", "reply-query", "recorded-request", "wire-encode", "journal-insert", "journal-select", "describe-transport", "effect-open", "effect-reply", "post-send-db", "recorded-request-after-input"} {
		t.Run(scenario, func(t *testing.T) {
			f, _ := remoteFixture(t, false)
			c := enableFixtureAway(t, f)
			seedRemote(t, f, 1, "reply ready")
			waitFor(t, "initial turn", 5*time.Second, f.has("turn_ended", 1))
			lv, err := f.run.get(1)
			if err != nil {
				t.Fatal(err)
			}
			f.run.Close() // stop only this fixture's followers before fault injection
			if err := f.st.AcknowledgeCatchup(context.Background(), 1, "1"); err != nil {
				t.Fatal(err)
			}
			var invalidations int
			m := f.run.Remotes["build"]
			m.Failed = func(error) { invalidations++; c.connected.Store(false) }
			f.run.Remotes["build"] = m
			remote := lv.io.(*machineio.Remote)
			open := remote.Open
			calls := 0
			remote.Open = func(ctx context.Context) (net.Conn, *workerproto.Connection, error) {
				calls++
				if scenario == "describe-transport" || (scenario == "effect-open" && calls == 2) {
					return nil, nil, errors.New("synthetic transport failure")
				}
				conn, peer, err := open(ctx)
				if err == nil && scenario == "effect-reply" && calls == 2 {
					conn = &transformReply{Conn: conn, reader: bufio.NewReader(conn), change: func(msg workerproto.Message) workerproto.Message { msg.ID = "wrong-response"; return msg }}
				}
				return conn, peer, err
			}
			defer func() { remote.Open = open }()
			exec := func(query string) {
				t.Helper()
				if _, err := f.st.DB.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			a := agent.Actions{Write: [][]byte{[]byte("reply accepted\n")}}
			switch scenario {
			case "encode":
				a = agent.Actions{Keys: []agent.Part{{Key: "unknown-key"}}}
			case "input-query":
				lv.answerPending = 999999
			case "reply-query":
				exec(`ALTER TABLE session_machine_actions RENAME TO fixture_actions`)
				defer exec(`ALTER TABLE fixture_actions RENAME TO session_machine_actions`)
				a = agent.Actions{Reply: []agent.HookReply{{Call: "synthetic", Body: json.RawMessage(`{}`)}}}
			case "recorded-request", "recorded-request-after-input":
				if scenario == "recorded-request" {
					a.Write = nil
				}
				rep := agent.HookReply{Call: "synthetic", Body: []byte(`{}`)}
				a.Reply = []agent.HookReply{rep}
				key := "hook-" + digestRead(append(append([]byte(rep.Call), 0), rep.Body...))
				if _, err := f.st.DB.Exec(`INSERT INTO session_machine_actions(session_id,run,operation,key,request,state,inputs) VALUES(1,?,'answer',?,'invalid','pending','[]')`, remote.Target.Run, key); err != nil {
					t.Fatal(err)
				}
			case "wire-encode":
				a = agent.Actions{Reply: []agent.HookReply{{Call: "synthetic", Body: json.RawMessage(`"` + strings.Repeat("x", workerproto.MaxFrame) + `"`)}}}
			case "journal-insert":
				exec(`CREATE TRIGGER fixture_refuse BEFORE INSERT ON session_machine_actions BEGIN SELECT RAISE(ABORT,'synthetic journal refusal'); END`)
			case "journal-select":
				exec(`CREATE TRIGGER fixture_ignore BEFORE INSERT ON session_machine_actions BEGIN SELECT RAISE(IGNORE); END`)
			case "post-send-db":
				exec(`CREATE TRIGGER fixture_update BEFORE UPDATE ON session_machine_actions BEGIN SELECT RAISE(ABORT,'synthetic commit refusal'); END`)
			}
			before := remoteAvailabilitySnapshot(t, f)
			err = f.run.actRemote(lv, a, func(bool) {})
			if err == nil {
				t.Fatal("injected failure was ignored")
			}
			transport := scenario == "describe-transport" || scenario == "effect-open" || scenario == "effect-reply" || scenario == "post-send-db"
			after := remoteAvailabilitySnapshot(t, f)
			if transport {
				if invalidations == 0 || c.connected.Load() || before == after {
					t.Fatalf("remote failure not invalidated: callbacks=%d err=%v", invalidations, err)
				}
				if scenario != "describe-transport" && calls != 2 {
					t.Fatalf("effect was not attempted once: %d", calls)
				}
			} else {
				if invalidations != 0 || !c.connected.Load() || before != after {
					t.Fatalf("local failure invalidated machine: callbacks=%d err=%v\nbefore=%safter=%s", invalidations, err, before, after)
				}
				want := 1
				if scenario == "recorded-request-after-input" {
					want = 2
				}
				if calls != want {
					t.Fatalf("unexpected RPC count: %d, want %d", calls, want)
				}
			}
		})
	}
}
