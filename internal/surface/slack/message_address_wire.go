package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// messageAddressWireInput holds facts the caller established outside the
// message object. Workspace is always required: a message's team field names
// the author's team, not the conversation's workspace, so it is never used.
// Channel is required when the object carries none (history and replies
// records, the root object of a broadcast); when both are present they must
// agree. The decoder does not authenticate either value.
type messageAddressWireInput struct {
	Workspace string
	Channel   string
}

// messageAddressFacts are the observed address facts of one message object.
// ID is the message's own timestamp, kept as the exact wire string; for an
// edit or delete it is the original message's identity, never the event's own
// time. Root is nil for a channel post, including a thread parent whose
// thread_ts names itself, and for a delete without its previous message.
// ChannelType is the observed channel_type, empty when absent; Direct reports
// only that it was "im". Neither proves who sent the message or grants access.
type messageAddressFacts struct {
	Workspace   string
	Channel     string
	ID          string
	Root        *inboundThreadRoot
	Kind        inboundMessageKind
	ChannelType string
	Direct      bool
}

// These diagnostics are fixed strings: they never carry message text, IDs,
// timestamps or other payload content.
var (
	errMessageAddressInput       = errors.New("slack: message address needs a trusted workspace and one consistent channel")
	errMessageAddressMalformed   = errors.New("slack: malformed message address object")
	errMessageAddressUnsupported = errors.New("slack: unsupported message address shape")
	errMessageAddressIdentity    = errors.New("slack: missing or contradictory message address identity")
)

// messageAddressWireString is a JSON string field that remembers whether it
// was present. null and non-string values are malformed, not absent.
type messageAddressWireString struct {
	set   bool
	value string
}

func (s *messageAddressWireString) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return errMessageAddressMalformed
	}
	s.set = true
	return json.Unmarshal(data, &s.value)
}

// messageAddressWireRef is a nested message object; null is malformed.
type messageAddressWireRef struct {
	obj *messageAddressWireObject
}

func (r *messageAddressWireRef) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return errMessageAddressMalformed
	}
	r.obj = new(messageAddressWireObject)
	return json.Unmarshal(data, r.obj)
}

// messageAddressWireObject lists only the fields that address a message.
// Text, blocks, author and profile fields are deliberately not decoded.
type messageAddressWireObject struct {
	Type        messageAddressWireString `json:"type"`
	Subtype     messageAddressWireString `json:"subtype"`
	Channel     messageAddressWireString `json:"channel"`
	ChannelType messageAddressWireString `json:"channel_type"`
	TS          messageAddressWireString `json:"ts"`
	ThreadTS    messageAddressWireString `json:"thread_ts"`
	DeletedTS   messageAddressWireString `json:"deleted_ts"`
	Message     messageAddressWireRef    `json:"message"`
	Previous    messageAddressWireRef    `json:"previous_message"`
	Root        messageAddressWireRef    `json:"root"`
}

// UnmarshalJSON checks recognized members before struct decoding can fold
// their case or choose a repeated value. Nested message references use the
// same check. Opaque fields are skipped, never interpreted as address facts.
func (m *messageAddressWireObject) UnmarshalJSON(data []byte) error {
	if !utf8.Valid(data) {
		return errMessageAddressMalformed
	}
	// Preserve the existing top-level null classification; nested references
	// reject null in messageAddressWireRef.UnmarshalJSON.
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return errMessageAddressMalformed
	}
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return errMessageAddressMalformed
		}
		key, ok := token.(string)
		if !ok {
			return errMessageAddressMalformed
		}
		for _, canonical := range [...]string{"type", "subtype", "channel", "channel_type", "ts", "thread_ts",
			"deleted_ts", "message", "previous_message", "root"} {
			if !strings.EqualFold(key, canonical) {
				continue
			}
			if key != canonical || seen[key] {
				return errMessageAddressMalformed
			}
			seen[key] = true
			break
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return errMessageAddressMalformed
		}
	}
	// The alias avoids reentering this method for this object; reference
	// fields still invoke it for every nested object read by this decoder.
	type plain messageAddressWireObject
	return json.Unmarshal(data, (*plain)(m))
}

// decodeMessageAddressWire classifies one Slack message object (an Events API
// event, or a message record from history or replies) into address facts. It
// decides nothing about authors, admission, text or delivery. Any error
// returns zero facts.
func decodeMessageAddressWire(in messageAddressWireInput, data []byte) (messageAddressFacts, error) {
	if in.Workspace == "" {
		return messageAddressFacts{}, errMessageAddressInput
	}
	var ev messageAddressWireObject
	if json.Unmarshal(data, &ev) != nil {
		return messageAddressFacts{}, errMessageAddressMalformed
	}
	if !ev.Type.set || ev.Type.value != "message" {
		return messageAddressFacts{}, errMessageAddressUnsupported
	}
	channel, err := messageAddressChannel(in.Channel, ev.Channel)
	if err != nil {
		return messageAddressFacts{}, err
	}
	facts := messageAddressFacts{Workspace: in.Workspace, Channel: channel}
	if ev.ChannelType.set {
		if ev.ChannelType.value == "" {
			return messageAddressFacts{}, errMessageAddressMalformed
		}
		facts.ChannelType = ev.ChannelType.value
		facts.Direct = facts.ChannelType == "im"
	}

	switch {
	case !ev.Subtype.set, ev.Subtype.value == "thread_broadcast":
		if ev.DeletedTS.set || ev.Message.obj != nil || ev.Previous.obj != nil {
			return messageAddressFacts{}, errMessageAddressUnsupported
		}
		id, root, err := facts.posted(&ev)
		if err != nil {
			return messageAddressFacts{}, err
		}
		facts.ID, facts.Root = id, root
		switch {
		case ev.Subtype.set:
			// A broadcast is one reply that is also shown in the channel:
			// it keeps its original root and is never a second channel post.
			if root == nil {
				return messageAddressFacts{}, errMessageAddressIdentity
			}
			facts.Kind = inboundReplyBroadcast
		case root != nil:
			facts.Kind = inboundReply
		default:
			facts.Kind = inboundChannelPost
		}

	case ev.Subtype.value == "message_changed":
		msg := ev.Message.obj
		if msg == nil || ev.DeletedTS.set {
			return messageAddressFacts{}, errMessageAddressIdentity
		}
		if msg.Subtype.set && msg.Subtype.value != "thread_broadcast" {
			return messageAddressFacts{}, errMessageAddressUnsupported
		}
		if err := messageAddressEventTime(ev.TS); err != nil {
			return messageAddressFacts{}, err
		}
		if msg.DeletedTS.set || msg.Message.obj != nil || msg.Previous.obj != nil {
			return messageAddressFacts{}, errMessageAddressUnsupported
		}
		if msg.Channel.set && msg.Channel.value != channel {
			return messageAddressFacts{}, errMessageAddressIdentity
		}
		id, root, err := facts.posted(msg)
		if err != nil {
			return messageAddressFacts{}, err
		}
		if msg.Subtype.set && root == nil {
			return messageAddressFacts{}, errMessageAddressIdentity
		}
		if err := facts.samePrevious(ev.Previous.obj, id, root); err != nil {
			return messageAddressFacts{}, err
		}
		facts.ID, facts.Root, facts.Kind = id, root, inboundEdit

	case ev.Subtype.value == "message_deleted":
		if ev.Message.obj != nil {
			return messageAddressFacts{}, errMessageAddressUnsupported
		}
		if err := messageAddressEventTime(ev.TS); err != nil {
			return messageAddressFacts{}, err
		}
		id, err := messageAddressStamp(ev.DeletedTS)
		if err != nil {
			return messageAddressFacts{}, err
		}
		var root *inboundThreadRoot
		if prev := ev.Previous.obj; prev != nil {
			if root, err = facts.rootOf(id, prev.ThreadTS); err != nil {
				return messageAddressFacts{}, err
			}
			if err := facts.samePrevious(prev, id, root); err != nil {
				return messageAddressFacts{}, err
			}
		}
		facts.ID, facts.Root, facts.Kind = id, root, inboundDelete

	default:
		return messageAddressFacts{}, errMessageAddressUnsupported
	}
	return facts, nil
}

// messageAddressChannel joins the trusted channel input with the object's own.
func messageAddressChannel(trusted string, wire messageAddressWireString) (string, error) {
	switch {
	case wire.set && wire.value == "":
		return "", errMessageAddressMalformed
	case wire.set && trusted != "" && wire.value != trusted:
		return "", errMessageAddressInput
	case wire.set:
		return wire.value, nil
	case trusted == "":
		return "", errMessageAddressInput
	}
	return trusted, nil
}

// posted returns the identity and thread root of a posted message object and
// checks that an embedded root object names that same root.
func (f messageAddressFacts) posted(m *messageAddressWireObject) (string, *inboundThreadRoot, error) {
	id, err := messageAddressStamp(m.TS)
	if err != nil {
		return "", nil, err
	}
	root, err := f.rootOf(id, m.ThreadTS)
	if err != nil {
		return "", nil, err
	}
	if r := m.Root.obj; r != nil {
		if root == nil {
			return "", nil, errMessageAddressIdentity
		}
		// The root object is the parent itself: its ts is the reply's root
		// and its own thread_ts, when present, names itself.
		rootID, err := messageAddressStamp(r.TS)
		if err != nil {
			return "", nil, err
		}
		if same, err := messageAddressSameStamp(rootID, root.ID); err != nil || !same {
			return "", nil, errMessageAddressIdentity
		}
		if r.ThreadTS.set {
			rootThread, err := messageAddressStamp(r.ThreadTS)
			if err != nil {
				return "", nil, err
			}
			if same, err := messageAddressSameStamp(rootThread, rootID); err != nil || !same {
				return "", nil, errMessageAddressIdentity
			}
		}
		if r.Channel.set && r.Channel.value != f.Channel {
			return "", nil, errMessageAddressIdentity
		}
	}
	return id, root, nil
}

// rootOf binds a thread_ts to this workspace and channel. A missing thread_ts
// and a thread_ts naming the message itself (a thread parent) have no root.
func (f messageAddressFacts) rootOf(id string, thread messageAddressWireString) (*inboundThreadRoot, error) {
	if !thread.set {
		return nil, nil
	}
	rootID, err := messageAddressStamp(thread)
	if err != nil {
		return nil, err
	}
	same, err := messageAddressSameStamp(rootID, id)
	if err != nil {
		return nil, err
	}
	if same {
		return nil, nil
	}
	return &inboundThreadRoot{Workspace: f.Workspace, Channel: f.Channel, ID: rootID}, nil
}

// samePrevious checks that a mutation's previous_message, when present, is
// the same message in the same thread.
func (f messageAddressFacts) samePrevious(prev *messageAddressWireObject, id string, root *inboundThreadRoot) error {
	if prev == nil {
		return nil
	}
	if prev.Channel.set && prev.Channel.value != f.Channel {
		return errMessageAddressIdentity
	}
	prevID, err := messageAddressStamp(prev.TS)
	if err != nil {
		return err
	}
	if same, err := messageAddressSameStamp(prevID, id); err != nil || !same {
		return errMessageAddressIdentity
	}
	prevRoot, err := f.rootOf(id, prev.ThreadTS)
	if err != nil {
		return err
	}
	if (prevRoot == nil) != (root == nil) || (root != nil && *prevRoot != *root) {
		return errMessageAddressIdentity
	}
	return nil
}

// messageAddressEventTime checks a mutation event's own ts when present. It
// is the time of the change, never the changed message's identity.
func messageAddressEventTime(ts messageAddressWireString) error {
	if !ts.set {
		return nil
	}
	_, err := messageAddressStamp(ts)
	return err
}

// messageAddressStamp returns a present, well-formed, nonzero timestamp as
// its exact wire string. It never converts through a float.
func messageAddressStamp(s messageAddressWireString) (string, error) {
	if !s.set {
		return "", errMessageAddressIdentity
	}
	stamp, ok := parseHistoryTimestamp(s.value)
	if !ok || (stamp.seconds == "" && stamp.fraction == "") {
		return "", errMessageAddressMalformed
	}
	return s.value, nil
}

// messageAddressSameStamp compares two well-formed timestamps. Different
// spellings of one numeric value are ambiguous identities and are refused.
func messageAddressSameStamp(a, b string) (bool, error) {
	if a == b {
		return true, nil
	}
	pa, _ := parseHistoryTimestamp(a)
	pb, _ := parseHistoryTimestamp(b)
	if pa.compare(pb) == 0 {
		return false, errMessageAddressIdentity
	}
	return false, nil
}
