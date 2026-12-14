package slack

import (
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// inboundMessageKind is a normalized classification, not a wire subtype. Its
// zero value and unknown values are ambiguous and cannot become input.
type inboundMessageKind uint8

const (
	inboundChannelPost inboundMessageKind = iota + 1
	inboundReply
	inboundReplyBroadcast
	inboundEdit
	inboundDelete
)

// inboundThreadRoot binds an opaque root message ID to its original workspace
// and channel. The caller establishes this binding from authenticated facts.
type inboundThreadRoot struct {
	Workspace string
	Channel   string
	ID        string
}

// inboundAddressMessage contains normalized facts supplied by the caller. A
// channel post has no Root; replies (including broadcasts) require one whose
// ID differs from the message's own. Edits
// and deletes may name a root but never produce input. Author is already
// classified and must carry an ID: a zero Author refuses the projection.
// Text is already decoded. Direct and Service are independent facts.
//
// Integration owns wire classification, configured-workspace validation,
// author provenance and text normalization. This helper neither authenticates
// these facts nor decides authorization, calls, mentions or delivery deduplication.
type inboundAddressMessage struct {
	Workspace string
	Channel   string
	ID        string
	Root      *inboundThreadRoot
	Kind      inboundMessageKind
	Author    surface.Author
	Text      string
	Direct    bool
	Service   bool
}

// projectInboundAddress returns at most one message. A false result with no
// error means a suppressed mutation; errors refuse the entire projection.
// Message and root IDs stay opaque: no timestamp or display-text inference is
// used. Workspace is checked for root binding, not encoded into Conversation;
// the integrating driver remains responsible for its workspace boundary.
func projectInboundAddress(m inboundAddressMessage) (surface.Inbound, bool, error) {
	if m.Workspace == "" || m.Channel == "" || m.ID == "" {
		return surface.Inbound{}, false, errors.New("slack: inbound requires workspace, channel and message identity")
	}
	if m.Root != nil && (m.Root.ID == "" || m.Root.Workspace != m.Workspace || m.Root.Channel != m.Channel) {
		return surface.Inbound{}, false, errors.New("slack: invalid inbound thread root binding")
	}
	conv := surface.Conversation{Channel: m.Channel}
	switch m.Kind {
	case inboundChannelPost:
		if m.Root != nil {
			return surface.Inbound{}, false, errors.New("slack: channel post cannot have a thread root")
		}
	case inboundReply, inboundReplyBroadcast:
		if m.Root == nil {
			return surface.Inbound{}, false, errors.New("slack: reply requires a thread root")
		}
		// A root message is not a reply inside its own thread. Deciding
		// whether it is a channel post is the caller's classification.
		if m.Root.ID == m.ID {
			return surface.Inbound{}, false, errors.New("slack: reply cannot be its own thread root")
		}
		conv.Thread = m.Root.ID
	case inboundEdit, inboundDelete:
		return surface.Inbound{}, false, nil
	default:
		return surface.Inbound{}, false, errors.New("slack: ambiguous inbound message kind")
	}
	// The zero Author is a Person with no identity. Unproven provenance must
	// never fall back to a person, so refuse rather than build a partial input.
	if m.Author.ID == "" {
		return surface.Inbound{}, false, errors.New("slack: inbound requires a classified author identity")
	}
	return surface.Inbound{
		Ref:     surface.MessageRef{Conv: conv, ID: m.ID},
		Author:  m.Author,
		Text:    m.Text,
		Direct:  m.Direct,
		Service: m.Service,
	}, true, nil
}
