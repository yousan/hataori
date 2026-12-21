package slack

import (
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// inboundMessageIdentity is the adapter's configured workspace, app and bot.
type inboundMessageIdentity struct {
	Workspace string
	Author    inboundAuthorIdentity
}

// inboundMessageFacts contains only normalized facts this constructor preserves
// or checks. The capture-backed decoder owns provenance, message classification,
// root binding and text decoding. Files, mentions and other message data require
// a separate integration contract; this is not a general Slack payload API.
type inboundMessageFacts struct {
	Workspace string
	Channel   string
	ID        string
	Root      *inboundThreadRoot
	Kind      inboundMessageKind
	Author    inboundAuthorProvenance
	Text      string
	Direct    bool
	Service   bool
}

// constructInboundMessage composes author classification and address projection.
// It returns at most one input, without side effects or authorization. People
// and other-app webhooks still require the core's ordinary authorization.
func constructInboundMessage(own inboundMessageIdentity, m inboundMessageFacts) (surface.Inbound, bool, error) {
	if own.Workspace == "" || m.Workspace == "" || m.Workspace != own.Workspace {
		return surface.Inbound{}, false, errors.New("slack: inbound workspace does not match configuration")
	}
	author := classifyInboundAuthor(own.Author, m.Author)
	if author == nil || author.Kind == surface.Bot || m.Service {
		return surface.Inbound{}, false, nil
	}
	return projectInboundAddress(inboundAddressMessage{
		Workspace: m.Workspace,
		Channel:   m.Channel,
		ID:        m.ID,
		Root:      m.Root,
		Kind:      m.Kind,
		Author:    *author,
		Text:      m.Text,
		Direct:    m.Direct,
		Service:   m.Service,
	})
}
