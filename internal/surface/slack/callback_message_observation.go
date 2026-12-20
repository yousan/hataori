package slack

// callbackMessageObservation is one of two distinct observations: a new
// message or an edit. Both retain the enclosing callback's exact event bytes
// and ACK/event/workspace identities. Neither grants provenance, admission,
// delivery status or authority to ACK or dispatch anything.
type callbackMessageObservation interface {
	callbackMessageObservation()
}

type callbackNewMessageObservation struct {
	Callback eventCallbackFacts
	Message  messageObservation
}

type callbackMessageEditObservation struct {
	Callback eventCallbackFacts
	Edit     messageEditObservation
}

func (callbackNewMessageObservation) callbackMessageObservation()  {}
func (callbackMessageEditObservation) callbackMessageObservation() {}

// observeCallbackMessageWire first checks the enclosing callback against a
// workspace supplied independently by the caller. Only that callback's Event
// bytes reach the existing new-message or edit decoder; its enclosing team is
// the address workspace. No caller-selected message object or channel can
// replace the event. Text is already decoded once, and missing author fields
// remain missing. Every failure returns nil, with no partial identity/content.
func observeCallbackMessageWire(expectedTeamID string, data []byte) (callbackMessageObservation, error) {
	callback, err := decodeEventCallbackWire(expectedTeamID, data)
	if err != nil {
		return nil, err
	}
	fields, ok := messageContentWireObject(callback.Event)
	if !ok {
		return nil, errMessageContentMalformed
	}
	in := messageAddressWireInput{Workspace: callback.TeamID}
	if subtype, ok := wireString(fields["subtype"]); ok && subtype == "message_changed" {
		edit, err := decodeMessageEditWire(in, callback.Event)
		if err != nil {
			return nil, err
		}
		return callbackMessageEditObservation{Callback: callback, Edit: edit}, nil
	}
	observations, err := observeMessageWire(in, callback.Event)
	if err != nil {
		return nil, err
	}
	return callbackNewMessageObservation{Callback: callback, Message: observations[0]}, nil
}
