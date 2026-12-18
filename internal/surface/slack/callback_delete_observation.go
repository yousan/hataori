package slack

import "errors"

// callbackDeleteObservation is the address of one deleted message, bound to
// the ACK, event and workspace identities of the callback that carried it.
// It keeps no event or payload bytes: a deletion's previous_message holds the
// deleted text, author, attachments, links and previews, and none of them is
// kept. It is an observation only: it grants no admission, delivery status or
// authority to ACK, look up or dispatch anything.
type callbackDeleteObservation struct {
	AckID   string
	EventID string
	TeamID  string
	Address messageAddressFacts
}

// This diagnostic is a fixed string: it never carries payload content.
var errCallbackDeleteUnsupported = errors.New("slack: message deletion callback required")

// observeCallbackDeleteWire first checks the enclosing callback against a
// workspace supplied independently by the caller. The callback's event must
// be a message_deleted event; only its exact Event bytes reach the existing
// address decoder, with the enclosing team as the address workspace, and the
// result must be a deletion. Every failure returns zero, with no partial
// identity, address or content.
func observeCallbackDeleteWire(expectedTeamID string, data []byte) (callbackDeleteObservation, error) {
	callback, err := decodeEventCallbackWire(expectedTeamID, data)
	if err != nil {
		return callbackDeleteObservation{}, err
	}
	fields, ok := messageContentWireObject(callback.Event)
	if !ok {
		return callbackDeleteObservation{}, errMessageContentMalformed
	}
	// The address decoder matches keys without regard to case, so refuse
	// duplicates and case aliases inside the previous message too.
	if previous, present := fields["previous_message"]; present {
		if _, ok := messageContentWireObject(previous); !ok {
			return callbackDeleteObservation{}, errMessageContentMalformed
		}
	}
	if subtype, ok := wireString(fields["subtype"]); !ok || subtype != "message_deleted" {
		return callbackDeleteObservation{}, errCallbackDeleteUnsupported
	}
	address, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: callback.TeamID}, callback.Event)
	if err != nil {
		return callbackDeleteObservation{}, err
	}
	if address.Kind != inboundDelete {
		return callbackDeleteObservation{}, errCallbackDeleteUnsupported
	}
	return callbackDeleteObservation{
		AckID: callback.AckID, EventID: callback.EventID, TeamID: callback.TeamID, Address: address,
	}, nil
}
