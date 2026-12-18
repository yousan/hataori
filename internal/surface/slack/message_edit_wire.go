package slack

import (
	"encoding/json"
	"errors"
)

// messageEditObservation is the observed new content of one edited message:
// the original message's address, the current text and the author fields, all
// read from the event's nested message object. Current.Address.Kind is always
// inboundEdit, and the address names the edited message, never the time of
// the edit. It is evidence only: it is not a new message, admits nothing,
// triggers no call, carries no self, bot or permission verdict and no
// delivery status. An absent author field stays absent; nothing fills it from
// the previous message, the outer event or an embedded root. Its fields are
// named apart from messageObservation's so that an edit cannot be converted
// into a new message's observation.
type messageEditObservation struct {
	Current messageContentFacts
	Author  messageAuthorFields
}

// Diagnostics never contain message text, identities or other payload data.
var (
	errMessageEditMalformed   = errors.New("slack: malformed message edit object")
	errMessageEditUnsupported = errors.New("slack: unsupported message edit shape")
)

// decodeMessageEditWire reads one message_changed event. The address comes
// from decodeMessageAddressWire, which takes the identity and root from the
// nested message and refuses a previous_message naming another message or
// thread. The text is the nested message's own text field, decoded once by
// decodeInboundText; the author fields are decodeMessageAuthorFields over the
// nested message's exact bytes. The outer event's ts and any text or author
// fields it carries, the previous_message's text and author, and an embedded
// root's text are never read.
//
// The event, the nested message, the previous message and any embedded root
// must each be one JSON object without repeated keys or differently cased
// spellings of the keys read here. The caller supplies the address context,
// as for decodeMessageAddressWire; nothing here authenticates it. Any error
// returns zero facts.
func decodeMessageEditWire(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
	event, ok := messageContentWireObject(data)
	if !ok {
		return messageEditObservation{}, errMessageEditMalformed
	}
	if kind, ok := wireString(event["type"]); !ok || kind != "message" {
		return messageEditObservation{}, errMessageEditUnsupported
	}
	rawSubtype, present := event["subtype"]
	if !present {
		return messageEditObservation{}, errMessageEditUnsupported
	}
	if subtype, ok := wireString(rawSubtype); !ok {
		return messageEditObservation{}, errMessageEditMalformed
	} else if subtype != "message_changed" {
		return messageEditObservation{}, errMessageEditUnsupported
	}
	current, hasCurrent := event["message"]
	var fields map[string]json.RawMessage
	if hasCurrent {
		if fields, ok = messageContentWireObject(current); !ok || !messageObservationAuthorKeysCanonical(current) {
			return messageEditObservation{}, errMessageEditMalformed
		}
	}
	if previous, present := event["previous_message"]; present {
		if _, ok := messageContentWireObject(previous); !ok {
			return messageEditObservation{}, errMessageEditMalformed
		}
	}

	address, err := decodeMessageAddressWire(in, data)
	if err != nil {
		return messageEditObservation{}, err
	}
	if address.Kind != inboundEdit || !hasCurrent {
		return messageEditObservation{}, errMessageEditUnsupported
	}
	if raw, present := fields["type"]; present {
		if kind, ok := wireString(raw); !ok || kind != "message" {
			return messageEditObservation{}, errMessageEditUnsupported
		}
	}
	text, ok := wireString(fields["text"])
	if !ok {
		return messageEditObservation{}, errMessageEditMalformed
	}
	author, err := decodeMessageAuthorFields(current)
	if err != nil {
		return messageEditObservation{}, err
	}
	return messageEditObservation{
		Current: messageContentFacts{Address: address, Text: decodeInboundText(text)},
		Author:  author,
	}, nil
}
