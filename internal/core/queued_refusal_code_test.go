package core

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

// The refusal of an initial input whose authority changed carries its stable
// reason_code next to the English reason, whose bytes are those written
// before codes (protocol 4.23).
func TestRevokedInitialInputRefusalCarriesReasonCode(t *testing.T) {
	f, id, sid, revoked := awayFixture(t)
	ctx := context.Background()
	raw, _ := json.Marshal(FirstInput{Principal: "owner", Text: "never dispatch revoked initial input", Key: "initial"})
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input=?,launch=0 WHERE id=?`, string(raw), sid); err != nil {
		t.Fatal(err)
	}
	*revoked = true
	var rejection error
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		rejection = f.core.RevalidateInitial(ctx, tx, sid)
		if errors.Is(rejection, ErrForbidden) {
			return nil
		}
		return rejection
	}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(rejection, ErrForbidden) {
		t.Fatalf("initial authority not rechecked: %v", rejection)
	}
	events := f.eventsOf(t, id, "machine_action")
	want := map[string]any{"action": "initial input", "state": "refused",
		"reason": "authorization or scope changed; initial delivery was withdrawn", "reason_code": "initial_withdrawn"}
	if len(events) != 1 || !reflect.DeepEqual(events[0], want) {
		t.Fatalf("refusal events %v, want one %v", events, want)
	}
}

// Every queued refusal has its own code and the words it had before codes.
func TestQueuedRefusalReasons(t *testing.T) {
	for r, want := range map[QueuedRefusal][2]string{
		AnswerNotAccepted: {"answer_not_accepted", "the original request no longer accepts this answer; no replacement request was answered"},
		AnswerWithdrawn:   {"answer_withdrawn", "authorization or scope changed; queued answer was withdrawn"},
		PendingWithdrawn:  {"pending_withdrawn", "authorization or scope changed; queued delivery was withdrawn"},
		InitialWithdrawn:  {"initial_withdrawn", "authorization or scope changed; initial delivery was withdrawn"},
	} {
		if code, reason := QueuedRefusalReason(r); code != want[0] || reason != want[1] {
			t.Errorf("%d: %q %q, want %q", r, code, reason, want)
		}
	}
}
