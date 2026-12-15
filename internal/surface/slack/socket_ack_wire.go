package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// ACK encode failures form a closed set. Like the decode failures, they never
// quote the envelope, so no identity or payload can reach a log through them.
var (
	errSocketAckUnsupported = errors.New("slack: socket envelope kind has no ACK frame")
	errSocketAckIdentity    = errors.New("slack: socket envelope ACK ID is unusable")
)

// socketAckWire is the whole outbound ACK. It has one field on purpose: an ACK
// names the delivery it acknowledges and carries nothing else, so no event ID,
// action identity, payload, response URL or token can be written into it.
type socketAckWire struct {
	EnvelopeID string `json:"envelope_id"`
}

// encodeSocketAck returns the bytes of the one ACK frame that a decoded
// envelope needs: a JSON object whose only member is envelope_id, equal byte
// for byte to env.AckID. It is pure: it writes to no socket and records no
// receipt. Hello needs no ACK and returns no frame and no error. Any other
// kind that is not an event or an interaction, an empty ACK ID, or one that is
// not valid UTF-8 returns no frame and an error. The ACK ID is never trimmed or
// repaired: a frame that would carry a different identity is not writable.
func encodeSocketAck(env socketEnvelope) ([]byte, error) {
	switch env.Kind {
	case socketEnvelopeHello:
		return nil, nil
	case socketEnvelopeEvent, socketEnvelopeInteractive:
	default:
		return nil, errSocketAckUnsupported
	}
	// encoding/json would replace invalid UTF-8 with U+FFFD, acknowledging an
	// identity that was never delivered.
	if env.AckID == "" || !utf8.ValidString(env.AckID) {
		return nil, errSocketAckIdentity
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// HTML escaping would still decode to the same string, but writing the ID's
	// own bytes keeps the frame comparable with the recorded ACK as sent.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(socketAckWire{EnvelopeID: env.AckID}); err != nil {
		return nil, errSocketAckIdentity
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
