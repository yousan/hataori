package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// messageMetadataObservation records only what one raw message says. Neither
// presence nor absence establishes app ownership, complete history, or delivery
// authority. EventType is preserved, including foreign and capture event types.
type messageMetadataObservation struct {
	Present   bool
	EventType string
	Key       string
}

var errMessageMetadataWire = errors.New("slack: invalid message metadata")

// decodeMessageMetadataWire reads only the exact message object's metadata;
// it never searches nested messages, request bodies, or neighboring objects.
// Malformed or ambiguous input returns no partial observation and a fixed error
// that cannot include message text, metadata values, or attacker-chosen keys.
func decodeMessageMetadataWire(raw []byte) (messageMetadataObservation, error) {
	fields, err := messageMetadataWireObject(raw)
	if err != nil {
		return messageMetadataObservation{}, errMessageMetadataWire
	}
	for key := range fields {
		if strings.EqualFold(key, "metadata") && key != "metadata" {
			return messageMetadataObservation{}, errMessageMetadataWire
		}
	}
	rawMetadata, present := fields["metadata"]
	if !present {
		return messageMetadataObservation{}, nil
	}
	metadata, err := messageMetadataWireObject(rawMetadata)
	if err != nil || len(metadata) != 2 {
		return messageMetadataObservation{}, errMessageMetadataWire
	}
	eventType, ok := messageMetadataWireString(metadata["event_type"])
	if !ok || eventType == "" {
		return messageMetadataObservation{}, errMessageMetadataWire
	}
	payload, err := messageMetadataWireObject(metadata["event_payload"])
	if err != nil || len(payload) != 1 {
		return messageMetadataObservation{}, errMessageMetadataWire
	}
	key, ok := messageMetadataWireString(payload["key"])
	if !ok || key == "" {
		return messageMetadataObservation{}, errMessageMetadataWire
	}
	return messageMetadataObservation{Present: true, EventType: eventType, Key: key}, nil
}

// encoding/json replaces unpaired UTF-16 surrogate escapes with U+FFFD. Refuse
// those escapes so malformed identities cannot alias a literal replacement rune.
func messageMetadataWireString(raw json.RawMessage) (string, bool) {
	value, ok := historyWireString(raw)
	if !ok {
		return "", false
	}
	// Unmarshal already validated JSON string syntax and escape lengths.
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		unit, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		if unit >= 0xd800 && unit <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return "", false
			}
			low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return "", false
			}
			i += 6
		} else if unit >= 0xdc00 && unit <= 0xdfff {
			return "", false
		}
	}
	return value, true
}

// messageMetadataWireObject rejects duplicate and case-aliased keys before a
// map can erase them. Other message fields remain opaque; metadata and payload
// objects are separately decoded through this same strict framing.
func messageMetadataWireObject(raw []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, errMessageMetadataWire
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errMessageMetadataWire
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, errMessageMetadataWire
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errMessageMetadataWire
		}
		for previous := range fields {
			if strings.EqualFold(previous, key) {
				return nil, errMessageMetadataWire
			}
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errMessageMetadataWire
		}
		fields[key] = value
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, errMessageMetadataWire
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errMessageMetadataWire
	}
	return fields, nil
}
