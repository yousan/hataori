package slack

import (
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

func TestClassifyInboundAuthor(t *testing.T) {
	own := inboundAuthorIdentity{AppID: "own-app", BotID: "own-bot"}
	human := inboundAuthorProvenance{AuthorID: "opaque/person", Human: true}
	bot := inboundAuthorProvenance{AuthorID: "opaque/bot-author", AppID: "other-app", BotID: "other-bot", Bot: true}
	webhook := inboundAuthorProvenance{AuthorID: "opaque/webhook", AppID: "other-app", IncomingWebhook: true}
	change := func(p inboundAuthorProvenance, edit func(*inboundAuthorProvenance)) inboundAuthorProvenance {
		edit(&p)
		return p
	}
	tests := []struct {
		name string
		own  inboundAuthorIdentity
		p    inboundAuthorProvenance
		want *surface.Author
	}{
		{"human", own, human, &surface.Author{Kind: surface.Person, ID: human.AuthorID}},
		{"external bot", own, bot, &surface.Author{Kind: surface.Bot, ID: bot.AuthorID}},
		{"external webhook", own, webhook, &surface.Author{Kind: surface.Webhook, ID: webhook.AuthorID}},
		{"webhook with bot identity", own, change(webhook, func(p *inboundAuthorProvenance) { p.BotID = "other-bot" }), &surface.Author{Kind: surface.Webhook, ID: webhook.AuthorID}},
		{"own app bot", own, change(bot, func(p *inboundAuthorProvenance) { p.AppID = own.AppID }), nil},
		{"own app webhook", own, change(webhook, func(p *inboundAuthorProvenance) { p.AppID = own.AppID }), nil},
		{"own bot", own, change(bot, func(p *inboundAuthorProvenance) { p.BotID = own.BotID }), nil},
		{"own bot webhook", own, change(webhook, func(p *inboundAuthorProvenance) { p.BotID = own.BotID }), nil},
		{"own app without provenance", own, inboundAuthorProvenance{AuthorID: "opaque", AppID: own.AppID}, nil},
		{"empty input", own, inboundAuthorProvenance{}, nil},
		{"author without provenance", own, inboundAuthorProvenance{AuthorID: "opaque"}, nil},
		{"automation identities without provenance", own, inboundAuthorProvenance{AuthorID: "opaque", AppID: "other-app", BotID: "other-bot"}, nil},
		{"empty human identity", own, change(human, func(p *inboundAuthorProvenance) { p.AuthorID = "" }), nil},
		{"empty bot identity", own, change(bot, func(p *inboundAuthorProvenance) { p.AuthorID = "" }), nil},
		{"empty webhook identity", own, change(webhook, func(p *inboundAuthorProvenance) { p.AuthorID = "" }), nil},
		{"human with app evidence", own, change(human, func(p *inboundAuthorProvenance) { p.AppID = "other-app" }), nil},
		{"human with bot evidence", own, change(human, func(p *inboundAuthorProvenance) { p.BotID = "other-bot" }), nil},
		{"human with own app", own, change(human, func(p *inboundAuthorProvenance) { p.AppID = own.AppID }), nil},
		{"human with own bot", own, change(human, func(p *inboundAuthorProvenance) { p.BotID = own.BotID }), nil},
		{"human and bot", own, change(bot, func(p *inboundAuthorProvenance) { p.Human = true }), nil},
		{"human and webhook", own, change(webhook, func(p *inboundAuthorProvenance) { p.Human = true }), nil},
		{"bot and webhook", own, change(bot, func(p *inboundAuthorProvenance) { p.IncomingWebhook = true }), nil},
		{"all provenance flags", own, change(bot, func(p *inboundAuthorProvenance) { p.Human, p.IncomingWebhook = true, true }), nil},
		{"bot missing app", own, change(bot, func(p *inboundAuthorProvenance) { p.AppID = "" }), nil},
		{"bot missing bot identity", own, change(bot, func(p *inboundAuthorProvenance) { p.BotID = "" }), nil},
		{"webhook missing app", own, change(webhook, func(p *inboundAuthorProvenance) { p.AppID = "" }), nil},
		{"missing configured app", inboundAuthorIdentity{BotID: own.BotID}, human, nil},
		{"missing configured bot", inboundAuthorIdentity{AppID: own.AppID}, human, nil},
		{"empty configuration", inboundAuthorIdentity{}, human, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyInboundAuthor(tt.own, tt.p)
			if tt.want == nil {
				if got != nil {
					t.Fatalf("classification = %+v, want refusal", got)
				}
				return
			}
			if got == nil || *got != *tt.want {
				t.Fatalf("classification = %+v, want %+v", got, tt.want)
			}
		})
	}
}
