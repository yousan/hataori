package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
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
	waitFor(t, "both sessions dispatchable after catch-up", 5*time.Second, func() bool {
		a, err := f.run.MachineAvailability(context.Background(), "build")
		if err != nil || a.State != "ready" {
			return false
		}
		// The last acknowledgement makes the machine ready before the other
		// follower's next poll clears its own catchingUp flag. Establish both
		// sessions' dispatch readiness before exercising the local refusal.
		for _, id := range []int64{1, 2} {
			lv, err := f.run.get(id)
			if err != nil {
				return false
			}
			lv.mu.Lock()
			err = f.run.dispatchAllowed(lv)
			lv.mu.Unlock()
			if err != nil {
				return false
			}
		}
		return true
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
			var invalidations, nilCauses int
			m := f.run.Remotes["build"]
			m.Failed = func(err error) {
				invalidations++
				if err == nil {
					nilCauses++
				}
				c.connected.Store(false)
			}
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
				if invalidations != 1 || nilCauses != 0 {
					t.Fatalf("machine not told the cause once: callbacks=%d without cause=%d", invalidations, nilCauses)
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

// A synthetic codec can return an answer too large for the wire even though
// the accepted answer has a durable identity. Exercise the real pending drain.
type oversizedPendingAnswerCodec struct {
	agent.Codec
	calls int
}

func (c *oversizedPendingAnswerCodec) Answer(a agent.Answer) (agent.Actions, error) {
	c.calls++
	return agent.Actions{Reply: []agent.HookReply{{Call: a.Request, Body: []byte(strings.Repeat("x", workerproto.MaxFrame))}}}, nil
}

func TestRemoteLocalRefusalRetiresOversizedPendingAnswer(t *testing.T) {
	for _, mode := range []string{"normal", "resolution-db-failure"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := remoteFixture(t, false)
			c := enableFixtureAway(t, f)
			seedRemote(t, f, 1, "reply ready")
			waitFor(t, "initial turn", 5*time.Second, f.has("turn_ended", 1))
			lv, err := f.run.get(1)
			if err != nil {
				t.Fatal(err)
			}
			f.run.Close()
			// These rows are an accepted synthetic answer and its bound caller turn,
			// not provider output. The normal receipt-key trigger supplies its identity.
			if _, err := f.st.DB.Exec(`UPDATE sessions SET state='running' WHERE id=1; UPDATE threads SET state='running' WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			var turn int64
			if err := f.st.DB.QueryRow(`INSERT INTO turns(session_id,started_by,principal,started_at) VALUES(1,'person','owner',?) RETURNING id`, time.Now().UnixMilli()).Scan(&turn); err != nil {
				t.Fatal(err)
			}
			var pending int64
			if err := f.st.DB.QueryRow(`INSERT INTO pending_inputs(session_id,request,data,context,caller_turn) VALUES(1,'synthetic-answer','{"text":"accepted"}','',?) RETURNING id`, turn).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			var receipt string
			if err := f.st.DB.QueryRow(`SELECT receipt_key FROM pending_inputs WHERE id=?`, pending).Scan(&receipt); err != nil || receipt == "" {
				t.Fatalf("missing durable answer identity: %q %v", receipt, err)
			}
			if err := f.st.AcknowledgeCatchup(context.Background(), 1, "1"); err != nil {
				t.Fatal(err)
			}
			var invalidations, rpcCalls int
			m := f.run.Remotes["build"]
			m.Failed = func(error) { invalidations++; c.connected.Store(false) }
			f.run.Remotes["build"] = m
			remote := lv.io.(*machineio.Remote)
			open := remote.Open
			remote.Open = func(ctx context.Context) (net.Conn, *workerproto.Connection, error) { rpcCalls++; return open(ctx) }
			defer func() { remote.Open = open }()
			codec := &oversizedPendingAnswerCodec{Codec: lv.codec}
			lv.codec = codec
			lv.upTo = pending
			f.run.RevalidatePending = nil // acceptance is explicitly constructed above
			before := remoteAvailabilitySnapshot(t, f)
			var journalBefore int
			if err := f.st.DB.QueryRow(`SELECT count(*) FROM session_machine_actions`).Scan(&journalBefore); err != nil {
				t.Fatal(err)
			}
			// A stale receipt key must not retire a newer accepted row with the same ID.
			message, err := remote.Request("answer", "stale-answer-proof", workerproto.Answer{Turn: "startup", Request: "synthetic-answer", Data: []byte(strings.Repeat("x", workerproto.MaxFrame))})
			if err != nil {
				t.Fatal(err)
			}
			err = f.run.machineEffectFor(context.Background(), lv, remote, message, "answer:"+strconv.FormatInt(pending, 10)+":"+receipt+"-stale")
			var local *localMachineActionError
			if !errors.As(err, &local) {
				t.Fatalf("missing local wire refusal: %v", err)
			}
			var retained int
			if err := f.st.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=? AND receipt_key=?`, pending, receipt).Scan(&retained); err != nil || retained != 1 {
				t.Fatalf("stale proof retired answer: %d %v", retained, err)
			}
			wantCalls := 1
			if mode == "resolution-db-failure" {
				if _, err := f.st.DB.Exec(`CREATE TRIGGER fixture_resolution BEFORE DELETE ON pending_inputs BEGIN SELECT RAISE(ABORT,'synthetic refusal resolution failure'); END`); err != nil {
					t.Fatal(err)
				}
				f.run.handOverPending(lv)
				var pendingCount, refusalCount, endedCount int
				if err := f.st.DB.QueryRow(`SELECT (SELECT count(*) FROM pending_inputs WHERE id=?),(SELECT count(*) FROM events WHERE kind='machine_action'),(SELECT count(*) FROM turns WHERE id=? AND ended_at IS NOT NULL)`, pending, turn).Scan(&pendingCount, &refusalCount, &endedCount); err != nil {
					t.Fatal(err)
				}
				if pendingCount != 1 || refusalCount != 0 || endedCount != 0 || !strings.Contains(f.log.String(), "synthetic refusal resolution failure") {
					t.Fatalf("failed resolution lost data or hid its error: pending=%d refusals=%d ended=%d", pendingCount, refusalCount, endedCount)
				}
				if _, err := f.st.DB.Exec(`DROP TRIGGER fixture_resolution`); err != nil {
					t.Fatal(err)
				}
				wantCalls++
			}
			// Repeated drains must not resubmit a terminally refused accepted answer.
			f.run.handOverPending(lv)
			f.run.handOverPending(lv)
			var remaining, refusals, ended, journalAfter int
			for _, q := range []struct {
				sql  string
				dest *int
			}{
				{`SELECT count(*) FROM pending_inputs WHERE session_id=1`, &remaining},
				{`SELECT count(*) FROM events WHERE thread_id=1 AND kind='machine_action' AND json_extract(data,'$.action')='answer' AND json_extract(data,'$.state')='refused'`, &refusals},
				{`SELECT count(*) FROM turns WHERE session_id=1 AND ended_at IS NOT NULL AND reason='not delivered'`, &ended},
				{`SELECT count(*) FROM session_machine_actions`, &journalAfter},
			} {
				if err := f.st.DB.QueryRow(q.sql).Scan(q.dest); err != nil {
					t.Fatal(err)
				}
			}
			if remaining != 0 || refusals != 1 || ended != 1 || codec.calls != wantCalls {
				t.Errorf("answer did not terminate once: pending=%d refusals=%d ended=%d codec calls=%d", remaining, refusals, ended, codec.calls)
			}
			if rpcCalls != wantCalls || journalAfter != journalBefore {
				t.Errorf("local refusal attempted effect/journal: RPCs=%d journal=%d/%d", rpcCalls, journalAfter, journalBefore)
			}
			if after := remoteAvailabilitySnapshot(t, f); after != before || invalidations != 0 || !c.connected.Load() {
				t.Errorf("pending-answer refusal changed machine: callbacks=%d before=%s after=%s", invalidations, before, after)
			}

		})
	}
}
