package runner

import (
	"encoding/json"
	"testing"
	"time"
)

// After a failed remote effect the runner reports the session's read error
// and records the machine away. When the machine refuses immediately, for an
// incompatible protocol major, the away event must carry that reason with
// both versions: no later read emits a corrected event.
func TestAwayReadFailureKeepsImmediateRefusalReason(t *testing.T) {
	f, _ := remoteFixture(t, false)
	now := time.Now().UnixMilli()
	if _, err := f.st.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at,machine,repo) VALUES(7,'s','7','owner','creating',?,?,'build','fixture')`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,launch) VALUES(7,7,'fake','creating',?,?,1)`, now, now); err != nil {
		t.Fatal(err)
	}
	const reason = "protocol: worker protocol 2.0 is incompatible with main protocol 1.4"
	var reported []error
	// A runner of its own, so no poll observes the refusal first.
	r := &Runner{Store: f.st, AwayEnabled: true, AwayGrace: time.Hour, Remotes: map[string]RemoteMachine{"build": {
		Connection: func() Connection { return Connection{Token: "generation", Reason: reason, Immediate: true} },
		Failed:     func(err error) { reported = append(reported, err) },
	}}}
	r.noteRemoteReadFailure(&live{id: 7, remote: true})
	if len(reported) != 1 || reported[0] != nil {
		t.Fatalf("read failure reported %v", reported)
	}
	var data []byte
	if err := f.st.DB.QueryRow(`SELECT data FROM events WHERE kind='machine_availability' AND thread_id=7 ORDER BY pos DESC LIMIT 1`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	var event struct{ Machine, State, Reason string }
	if err := json.Unmarshal(data, &event); err != nil || event.Machine != "build" || event.State != "away" || event.Reason != reason {
		t.Fatalf("away event %s %v", data, err)
	}
}
