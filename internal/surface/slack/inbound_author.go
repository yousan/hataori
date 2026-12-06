package slack

import "github.com/yousan/hataori/internal/surface"

// inboundAuthorIdentity contains the adapter's configured app and bot identities.
// Both must be known before any author can be classified.
type inboundAuthorIdentity struct {
	AppID string
	BotID string
}

// inboundAuthorProvenance is verified, normalized evidence, not a Slack payload.
// The capture-backed decoder owns establishing these facts from service output.
// Exactly one provenance flag must be true. Automation requires an AppID;
// a bot also requires its BotID. A webhook may supply a BotID when known.
// AuthorID is opaque and is preserved independently of the app/bot identities.
type inboundAuthorProvenance struct {
	AuthorID        string
	AppID           string
	BotID           string
	Human           bool
	Bot             bool
	IncomingWebhook bool
}

// classifyInboundAuthor returns nil for own identities or unproven/contradictory
// evidence. A non-nil result is classification only: Bot remains Bot for the
// caller to drop, and Webhook still needs the core's ordinary authorization.
// This helper never looks up people or derives identities from names or text.
func classifyInboundAuthor(own inboundAuthorIdentity, p inboundAuthorProvenance) *surface.Author {
	if own.AppID == "" || own.BotID == "" || p.AuthorID == "" {
		return nil
	}
	if p.AppID == own.AppID || p.BotID == own.BotID {
		return nil
	}
	flags := 0
	for _, verified := range []bool{p.Human, p.Bot, p.IncomingWebhook} {
		if verified {
			flags++
		}
	}
	if flags != 1 {
		return nil
	}
	switch {
	case p.Human:
		if p.AppID != "" || p.BotID != "" {
			return nil
		}
		return &surface.Author{Kind: surface.Person, ID: p.AuthorID}
	case p.Bot:
		if p.AppID == "" || p.BotID == "" {
			return nil
		}
		return &surface.Author{Kind: surface.Bot, ID: p.AuthorID}
	case p.IncomingWebhook:
		if p.AppID == "" {
			return nil
		}
		return &surface.Author{Kind: surface.Webhook, ID: p.AuthorID}
	}
	return nil
}
