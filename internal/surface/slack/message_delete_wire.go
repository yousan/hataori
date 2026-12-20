package slack

import (
	"encoding/json"
	"errors"
)

// messageDeleteFacts identifies only the original message observed deleted.
// Root stays unknown (nil) without previous_message, as in the address decoder.
// No content, author evidence, admission or delivery status is retained.
type messageDeleteFacts struct {
	Workspace string
	Channel   string
	ID        string
	Root      *inboundThreadRoot
}

var errMessageDeleteMalformed = errors.New("slack: malformed deletion observation")

// decodeMessageDeleteWire observes a deletion using the existing address
// decoder. The caller supplies its address context; this performs no admission,
// dispatch or deletion. Every refusal returns zero facts and a fixed diagnostic.
func decodeMessageDeleteWire(in messageAddressWireInput, data []byte) (messageDeleteFacts, error) {
	if !messageDeleteWireObject(data) {
		return messageDeleteFacts{}, errMessageDeleteMalformed
	}
	address, err := decodeMessageAddressWire(in, data)
	if err != nil {
		return messageDeleteFacts{}, err
	}
	if address.Kind != inboundDelete {
		return messageDeleteFacts{}, errMessageAddressUnsupported
	}
	var ev messageAddressWireObject
	if json.Unmarshal(data, &ev) != nil {
		return messageDeleteFacts{}, errMessageDeleteMalformed
	}
	// Embedded roots are parent messages, not further mutations or nested
	// roots. posted validates their own identity, not another mutation inside.
	roots := []*messageAddressWireObject{ev.Root.obj}
	if ev.Previous.obj != nil {
		roots = append(roots, ev.Previous.obj.Root.obj)
	}
	for _, root := range roots {
		if root != nil && (root.DeletedTS.set || root.Message.obj != nil || root.Previous.obj != nil || root.Root.obj != nil) {
			return messageDeleteFacts{}, errMessageAddressUnsupported
		}
	}
	// The address decoder checks deleted_ts against previous_message.ts and
	// derives the root from previous_message.thread_ts. Also check embedded
	// root objects and any outer thread identity; neither may override it.
	if prev := ev.Previous.obj; prev != nil {
		if prev.DeletedTS.set || prev.Message.obj != nil || prev.Previous.obj != nil {
			return messageDeleteFacts{}, errMessageAddressUnsupported
		}
		if _, _, err := address.posted(prev); err != nil {
			return messageDeleteFacts{}, err
		}
	}
	if ev.ThreadTS.set {
		root, err := address.rootOf(address.ID, ev.ThreadTS)
		if err != nil {
			return messageDeleteFacts{}, err
		}
		if (root == nil) != (address.Root == nil) || (root != nil && *root != *address.Root) {
			return messageDeleteFacts{}, errMessageAddressIdentity
		}
	}
	if ev.Root.obj != nil {
		probe := ev
		probe.TS = ev.DeletedTS
		probe.ThreadTS = messageAddressWireString{}
		if address.Root != nil {
			probe.ThreadTS = messageAddressWireString{set: true, value: address.Root.ID}
		}
		if _, _, err := address.posted(&probe); err != nil {
			return messageDeleteFacts{}, err
		}
	}
	return messageDeleteFacts{Workspace: address.Workspace, Channel: address.Channel, ID: address.ID, Root: address.Root}, nil
}

// Refuse duplicate keys and case aliases before encoding/json can choose an
// identity. Recurse through exactly the objects the address decoder reads;
// content and author fields are never interpreted as deletion evidence.
func messageDeleteWireObject(data []byte) bool {
	fields, ok := decodeAuthTestObject(data)
	if !ok || !wireKeysCanonical(fields, "type", "subtype", "channel", "channel_type", "ts", "thread_ts",
		"deleted_ts", "message", "previous_message", "root") {
		return false
	}
	for _, key := range [...]string{"message", "previous_message", "root"} {
		if raw, present := fields[key]; present && !messageDeleteWireObject(raw) {
			return false
		}
	}
	return true
}
