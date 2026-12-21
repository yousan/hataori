package slack

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

var errSocketEventExchangeInvalid = errors.New("slack: socket event exchange requires an event coordinator and frame writer")

// socketFrameWriter writes one complete ACK frame unchanged. Success means the
// write finished, not that it was scheduled. It must honor ctx when blocking;
// concurrent calls must be safe (including serialization if the transport needs
// it). Its error text never leaves exchangeSocketEvent.
type socketFrameWriter func(context.Context, []byte) error

// exchangeSocketEvent joins the captured events_api wire format to an existing
// event coordinator. Workspace and conversation must already be verified by the
// caller; this helper neither derives nor authenticates them from the payload.
// Other envelope kinds are refused before any write or event admission.
//
// Each delivery writes its own encoded envelope ACK, including duplicates. The
// coordinator waits for that write before queue admission and retains its event
// receipts across replacement writers on reconnect. Keep the same coordinator
// and queue across those connections; this helper owns no connection lifecycle.
//
// Outcomes and completion results are the coordinator's ownership contract,
// unchanged: an unacknowledged delivery belongs to Slack, whereas an acknowledged
// event refused or canceled before beginning returns a retained obligation.
// Callers must keep and dispatch that obligation; a sink that began is never
// retried, even if it failed. No payload or writer error text is returned.
func exchangeSocketEvent(ctx context.Context, d *eventDelivery, workspace string, conv surface.Conversation, body []byte, write socketFrameWriter) (eventDeliveryOutcome, error) {
	unacknowledged := eventDeliveryOutcome{Status: eventDeliveryUnacknowledged}
	if d == nil || write == nil {
		return unacknowledged, errSocketEventExchangeInvalid
	}
	env, err := decodeSocketEnvelope(body)
	if err != nil {
		return unacknowledged, err
	}
	if env.Kind != socketEnvelopeEvent {
		return unacknowledged, errSocketEnvelopeUnsupported
	}
	return d.receive(ctx, env, workspace, conv, func(ctx context.Context, id string) error {
		frame, err := encodeSocketAck(socketEnvelope{Kind: socketEnvelopeEvent, AckID: id})
		if err != nil {
			return err
		}
		return write(ctx, frame)
	})
}
