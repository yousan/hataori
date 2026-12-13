package runner

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
)

// A queued input bound to an accepted deferred record whose stored data no
// longer decodes is withdrawn once, and the session's later queued input
// still reaches the codec instead of waiting behind it forever.
func TestPendingUndecodableDeferredDoesNotBlockQueue(t *testing.T) {
	x := storedReader(t, &subscriptionHeldCodec{})
	x.r.Machine = &session.Machine{Store: x.r.Store}
	co := &core.Core{Store: x.r.Store, Machine: x.r.Machine, Log: x.r.Log}
	co.Deferred = &core.DeferredInputs{Core: co}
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
	if _, err := x.r.Store.DB.Exec(`INSERT INTO deferred_sends(id,scope,issuer,key,target,session,state,data,input_ref,created_at,updated_at)
		VALUES(1,'s',1,'k',1,1,'accepted','{','1',0,0)`); err != nil {
		t.Fatal(err)
	}

	for poll := 0; poll < 3; poll++ {
		x.lv.warmPending, x.lv.upTo = false, 2
		x.r.handOverPending(x.lv)
	}
	if !reflect.DeepEqual(codec.inputs, []string{"2"}) {
		t.Fatalf("delivered %v, want only the later input once", codec.inputs)
	}
	if pendingRows(t, x) != 1 || withdrawnNotices(t, x) != 1 {
		t.Fatalf("undecodable input: rows=%d notices=%d", pendingRows(t, x), withdrawnNotices(t, x))
	}
	var state string
	if err := x.r.Store.DB.QueryRow(`SELECT state FROM deferred_sends WHERE id=1`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "refused" {
		t.Fatalf("undecodable record left %s", state)
	}
}
