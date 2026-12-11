package runner

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
)

// A frozen handoff whose stored batch no longer decodes cannot be reconciled
// with its receiver. It ends failed with a recorded reason at the first poll,
// is never handed to the codec again, and the session's later queued input
// still reaches the codec once instead of waiting behind it forever. Either
// the receiver probe that starts each poll or the queued input's own check
// may find it first.
func TestPendingUndecodableHandoffDoesNotBlockQueue(t *testing.T) {
	t.Run("receiver probe", func(t *testing.T) { undecodableHandoffQueue(t, true) })
	t.Run("queued input check", func(t *testing.T) { undecodableHandoffQueue(t, false) })
}

func undecodableHandoffQueue(t *testing.T, probe bool) {
	x := storedReader(t, &subscriptionHeldCodec{})
	x.r.Machine = &session.Machine{Store: x.r.Store}
	co := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log}
	co.Deferred = &core.DeferredInputs{Core: co}
	x.r.Deferred = co.Deferred
	x.r.RevalidatePending = co.RevalidatePending
	codec := x.lv.codec.(*subscriptionHeldCodec)

	for id, origin := range map[int64]*session.InputOrigin{
		1: {Principal: "owner", Key: core.DeferredKeyPrefix + "1", Via: "deferred", Text: "deferred"},
		2: {Principal: "owner", Text: "later"},
	} {
		data, err := json.Marshal(session.PendingInput{Input: control.Input{Text: origin.Text}, Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data) VALUES(?,1,?)`, id, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.r.Store.DB.Exec(`INSERT INTO deferred_sends(id,scope,issuer,key,target,session,state,data,input_ref,handoff,created_at,updated_at)
		VALUES(1,'s',1,'k',1,1,'handoff','{}','1','{',0,0)`); err != nil {
		t.Fatal(err)
	}

	for poll := 0; poll < 3; poll++ {
		// The order of one poll: the receiver probe, then queued input.
		x.lv.warmPending, x.lv.upTo = false, 2
		ready := true
		if probe {
			var err error
			if ready, err = x.r.beforeDeferredRead(x.lv); err != nil {
				t.Fatalf("poll %d: the receiver probe still waits: %v", poll, err)
			}
		}
		if ready {
			x.r.handOverPending(x.lv)
		}
		if poll == 0 {
			var state, reason string
			if err := x.r.Store.DB.QueryRow(`SELECT state,reason FROM deferred_sends WHERE id=1`).Scan(&state, &reason); err != nil {
				t.Fatal(err)
			}
			if state != "failed" || reason != core.UndecodableHandoffReason {
				t.Fatalf("after one poll the undecodable handoff is %s (%q)", state, reason)
			}
		}
	}
	if !reflect.DeepEqual(codec.inputs, []string{"2"}) {
		t.Fatalf("delivered %v, want only the later input once", codec.inputs)
	}
	var queued int
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=1`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Fatal("the undecodable handoff's input is still queued")
	}
}
