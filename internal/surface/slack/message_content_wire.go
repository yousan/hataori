package slack

import (
	"encoding/json"
	"errors"
	"strings"
)

// messageContentFacts keeps one message's own decoded text with its observed
// address. It grants no author, permission, call, webhook or delivery status.
// Text has already passed through decodeInboundText and must not be parsed for
// markup again. Empty text is a valid, present string.
type messageContentFacts struct {
	Address messageAddressFacts
	Text    string
}

// Diagnostics never contain message text, identities or other payload data.
var (
	errMessageContentMalformed   = errors.New("slack: malformed message content object")
	errMessageContentUnsupported = errors.New("slack: unsupported message content shape")
)

// decodeMessageContentWire composes the existing address and text decoders for
// new messages, replies and broadcasts only. It reads text from the same object
// as the address, never an embedded root or a mutation's nested message. The
// caller supplies the address context; nothing here authenticates it or admits
// a message. Any error returns zero content facts.
func decodeMessageContentWire(in messageAddressWireInput, data []byte) (messageContentFacts, error) {
	fields, ok := messageContentWireObject(data)
	if !ok {
		return messageContentFacts{}, errMessageContentMalformed
	}
	if kind, ok := wireString(fields["type"]); !ok || kind != "message" {
		return messageContentFacts{}, errMessageContentUnsupported
	}
	if raw, present := fields["subtype"]; present {
		subtype, ok := wireString(raw)
		if !ok {
			return messageContentFacts{}, errMessageContentMalformed
		}
		if subtype != "thread_broadcast" {
			return messageContentFacts{}, errMessageContentUnsupported
		}
	}
	text, ok := wireString(fields["text"])
	if !ok {
		return messageContentFacts{}, errMessageContentMalformed
	}
	address, err := decodeMessageAddressWire(in, data)
	if err != nil {
		return messageContentFacts{}, err
	}
	return messageContentFacts{Address: address, Text: decodeInboundText(text)}, nil
}

// messageContentWireObject rejects repeated keys in the message and embedded
// roots before the address decoder can choose one value. encoding/json matches
// struct fields without regard to case: refuse noncanonical spellings of the
// fields it reads as well, so a differently cased key cannot override identity
// or shape. Unread fields carry no author or admission meaning here.
//
// encoding/json silently replaces malformed UTF-8 and unpaired UTF-16
// surrogate escapes with U+FFFD, in keys and values alike. Refuse the whole
// object, nested messages and embedded roots included, before any key or
// string is decoded, so no substituted text, identity or key reaches a caller
// and no other object's text can stand in for an invalid one.
func messageContentWireObject(data []byte) (map[string]json.RawMessage, bool) {
	if !interactionFieldsEncoding(data) {
		return nil, false
	}
	fields, ok := decodeAuthTestObject(data)
	if !ok {
		return nil, false
	}
	for key := range fields {
		for _, canonical := range [...]string{"type", "subtype", "channel", "channel_type", "ts", "thread_ts",
			"deleted_ts", "message", "previous_message", "root", "text"} {
			if key != canonical && strings.EqualFold(key, canonical) {
				return nil, false
			}
		}
	}
	if root, present := fields["root"]; present {
		if _, ok := messageContentWireObject(root); !ok {
			return nil, false
		}
	}
	return fields, true
}
