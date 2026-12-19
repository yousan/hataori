package slack

import (
	"bytes"
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// exchangeVerifiedSocketEvent is the bounded entry point for one received
// events_api frame. It checks the frame's enclosing workspace against
// expectedTeamID before exchangeSocketEvent may ACK or admit it, so a caller
// cannot acknowledge an event from another workspace by supplying a workspace
// argument.
//
// expectedTeamID must be established independently of this frame, and conv is
// an already-authorized conversation: both stay trusted caller inputs, and this
// helper derives neither. It takes one owned copy of frame and gives those same
// bytes to decodeEventCallbackWire and then to exchangeSocketEvent, so the
// caller's buffer cannot substitute another frame between the two stages.
//
// Any verification failure, or cancellation before admission, returns an
// unacknowledged outcome: nothing is written, nothing reaches the sink, and
// Slack still owns redelivery. Past verification, outcomes and ownership are
// exchangeSocketEvent's, unchanged; keep the same coordinator across
// replacement writers. Errors are the fixed diagnostics of the reused stages
// and never quote the payload, an identity or writer text.
func exchangeVerifiedSocketEvent(ctx context.Context, d *eventDelivery, expectedTeamID string, conv surface.Conversation, frame []byte, write socketFrameWriter) (eventDeliveryOutcome, error) {
	unacknowledged := eventDeliveryOutcome{Status: eventDeliveryUnacknowledged}
	if d == nil || write == nil {
		return unacknowledged, errSocketEventExchangeInvalid
	}
	owned := bytes.Clone(frame)
	facts, err := decodeEventCallbackWire(expectedTeamID, owned)
	if err != nil {
		return unacknowledged, err
	}
	if ctx.Err() != nil {
		return unacknowledged, errEventDeliveryCanceled
	}
	return exchangeSocketEvent(ctx, d, facts.TeamID, conv, owned, write)
}
