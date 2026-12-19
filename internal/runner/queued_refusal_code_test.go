package runner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
)

// Each refusal of queued input the runner writes carries its stable
// reason_code next to the English reason, whose bytes are those written
// before codes (protocol 4.23).
func TestQueuedRefusalsCarryReasonCodes(t *testing.T) {
	for _, tc := range []struct {
		name, action, code, reason string
		answer, revoked            bool
	}{
		{"revoked pending input", "pending input", "pending_withdrawn", "authorization or scope changed; queued delivery was withdrawn", false, true},
		{"revoked answer", "answer", "answer_withdrawn", "authorization or scope changed; queued answer was withdrawn", true, true},
		{"answer not accepted", "answer", "answer_not_accepted", "the original request no longer accepts this answer; no replacement request was answered", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := placementRecordFixture(t)
			for _, q := range []string{
				`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at,machine) VALUES(1,'s','queued-refusal','owner','running',1,1,'local')`,
				`INSERT INTO sessions(id,thread_id,agent,state,last_seq,spec,created_at,updated_at,launch) VALUES(1,1,'fake','running',5,'',1,1,0)`,
				`INSERT INTO turns(id,session_id,started_by,principal,started_at) VALUES(1,1,'person','owner',1)`,
				`INSERT INTO machine_held_actions(id,thread_id,session_id,run,turn,request,kind,key,data,state,created_at) VALUES(1,1,1,'run',1,'q1','answer','q1','{}','dispatched',1)`,
			} {
				if _, err := f.st.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			insert := `INSERT INTO pending_inputs(id,session_id,request,data,context) VALUES(1,1,'','{"text":"queued","origin":{"turn":1,"principal":"owner"}}','')`
			if tc.answer {
				insert = `INSERT INTO pending_inputs(id,session_id,request,data,context,held_action) VALUES(1,1,'q1','{}','',1)`
			}
			if _, err := f.st.DB.Exec(insert); err != nil {
				t.Fatal(err)
			}
			if tc.revoked {
				f.run.RevalidatePending = func(context.Context, int64, int64) error { return core.ErrForbidden }
			}
			lv := &live{id: 1, seq: 5, files: map[string]int64{}}
			err := f.run.handOver(lv, 1, tc.answer, func() (agent.Actions, error) {
				if tc.revoked {
					t.Fatal("revoked input delivered")
				}
				return agent.Actions{}, errors.New("original request expired")
			})
			if err == nil {
				t.Fatal("refused input accepted")
			}
			var raw string
			if err := f.st.DB.QueryRow(`SELECT data FROM events WHERE kind='machine_action'`).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var d map[string]any
			if err := json.Unmarshal([]byte(raw), &d); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"action": tc.action, "state": "refused", "reason": tc.reason, "reason_code": tc.code}
			if len(d) != len(want) {
				t.Fatalf("event %s, want %v", raw, want)
			}
			for k, v := range want {
				if d[k] != v {
					t.Fatalf("event %s, want %v", raw, want)
				}
			}
		})
	}
}
