package runner

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
)

// A frozen handoff whose stored record no longer decodes cannot be reconciled
// with its receiver. It ends failed with a recorded reason at the first poll,
// is never handed to the codec again, and the session's later queued input
// still reaches the codec once instead of waiting behind it forever.
func TestPendingUndecodableHandoffDoesNotBlockQueue(t *testing.T) {
	for _, c := range []undecodableHandoff{
		// The receiver probe that starts each poll finds it first.
		{name: "receiver probe", probe: true, data: `{}`, batch: `{`},
		// The batch decodes but the instruction's data does not.
		{name: "broken data", probe: true, data: `{`, batch: `{"Run":"r","Key":"k"}`},
		// The queued input's own check finds it first.
		{name: "queued input check", data: `{}`, batch: `{`},
		// After a reconnect its input is restored as written first.
		{name: "written restore", probe: true, written: true, data: `{}`, batch: `{`},
		// Its delivery slot is no longer bound to it.
		{name: "unbound slot", probe: true, unbound: true, data: `{}`, batch: `{`},
	} {
		t.Run(c.name, func(t *testing.T) { c.run(t) })
	}
}

type undecodableHandoff struct {
	name                    string
	probe, written, unbound bool
	data, batch             string
}

func (c undecodableHandoff) run(t *testing.T) {
	x := storedReader(t, &subscriptionHeldCodec{})
	x.r.Machine = &session.Machine{Store: x.r.Store}
	co := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log}
	co.Deferred = &core.DeferredInputs{Core: co}
	x.r.Deferred = co.Deferred
	x.r.RevalidatePending = co.RevalidatePending
	codec := x.lv.codec.(*subscriptionHeldCodec)

	key := core.DeferredKeyPrefix + "1"
	if c.unbound {
		key = "ordinary-reused-slot"
	}
	for id, origin := range map[int64]*session.InputOrigin{
		1: {Principal: "owner", Key: key, Via: "deferred", Text: "deferred"},
		2: {Principal: "owner", Text: "later"},
	} {
		data, err := json.Marshal(session.PendingInput{Input: control.Input{Text: origin.Text}, Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		written := 0
		if id == 1 && (c.written || c.probe) {
			written = 1 // a frozen handoff's input is marked written with it
		}
		if _, err := x.r.Store.DB.Exec(`INSERT INTO pending_inputs(id,session_id,data,written) VALUES(?,1,?,?)`, id, string(data), written); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.r.Store.DB.Exec(`INSERT INTO deferred_sends(id,scope,issuer,key,target,session,state,data,input_ref,handoff,created_at,updated_at)
		VALUES(1,'s',1,'k',1,1,'handoff',?,'1',?,0,0)`, c.data, c.batch); err != nil {
		t.Fatal(err)
	}

	for poll := 0; poll < 3; poll++ {
		// The order of one poll: written restoration after a reconnect,
		// the receiver probe, then queued input.
		x.lv.warmPending, x.lv.deferredBlocked, x.lv.upTo = false, false, 2
		if c.written && poll == 0 {
			x.r.handOverWritten(x.lv)
		}
		ready := !x.lv.warmPending
		if c.probe && ready {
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
	if c.unbound {
		return // its row belongs to an ordinary input now
	}
	var queued int
	if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=1`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Fatal("the undecodable handoff's input is still queued")
	}
}
