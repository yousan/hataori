package slack

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These examples are normalized domain facts, not Slack wire payloads.
func inboundMessageExample() (inboundMessageIdentity, inboundMessageFacts) {
	return inboundMessageIdentity{
		Workspace: "workspace-a",
		Author:    inboundAuthorIdentity{AppID: "own-app", BotID: "own-bot"},
	}, inboundMessageFacts{
		Workspace: "workspace-a",
		Channel:   "channel-a",
		ID:        "message:000123.4567890123456789",
		Kind:      inboundChannelPost,
		Author:    inboundAuthorProvenance{AuthorID: "opaque/person", Human: true},
		Text:      "<@literal> & decoded text\n thread renamed: untouched ",
	}
}

func TestConstructInboundMessagePreservesAcceptedFacts(t *testing.T) {
	authors := []struct {
		facts inboundAuthorProvenance
		kind  surface.AuthorKind
	}{
		{inboundAuthorProvenance{AuthorID: "opaque/person", Human: true}, surface.Person},
		{inboundAuthorProvenance{AuthorID: "opaque/webhook", AppID: "other-app", IncomingWebhook: true}, surface.Webhook},
		{inboundAuthorProvenance{AuthorID: "opaque/webhook-bot", AppID: "other-app", BotID: "other-bot", IncomingWebhook: true}, surface.Webhook},
	}
	for i, author := range authors {
		for _, kind := range []inboundMessageKind{inboundChannelPost, inboundReply, inboundReplyBroadcast} {
			for _, direct := range []bool{false, true} {
				for _, emptyText := range []bool{false, true} {
					t.Run(fmt.Sprintf("author=%d/kind=%d/direct=%t/empty=%t", i, kind, direct, emptyText), func(t *testing.T) {
						own, m := inboundMessageExample()
						m.Author, m.Kind, m.Direct = author.facts, kind, direct
						if emptyText {
							m.Text = ""
						}
						conv := surface.Conversation{Channel: m.Channel}
						if kind != inboundChannelPost {
							m.Root = inboundAddressRoot()
							conv.Thread = m.Root.ID
						}
						before := m
						var rootBefore inboundThreadRoot
						if m.Root != nil {
							rootBefore = *m.Root
						}
						got, deliver, err := constructInboundMessage(own, m)
						want := surface.Inbound{
							Ref:    surface.MessageRef{Conv: conv, ID: m.ID},
							Author: surface.Author{Kind: author.kind, ID: author.facts.AuthorID},
							Text:   m.Text,
							Direct: direct,
						}
						// Whole-value equality checks that no authorization, call,
						// mention, file or other unsupported fact was invented.
						if err != nil || !deliver || !reflect.DeepEqual(got, want) {
							t.Fatalf("construction = %#v, %t, %v; want %#v", got, deliver, err, want)
						}
						if !reflect.DeepEqual(m, before) || (m.Root != nil && *m.Root != rootBefore) {
							t.Fatal("constructor changed caller facts")
						}
					})
				}
			}
		}
	}
}

func TestConstructInboundMessageRefusesUnsafeFacts(t *testing.T) {
	cases := []struct {
		name   string
		change func(*inboundMessageIdentity, *inboundMessageFacts)
	}{
		{"missing configured workspace", func(o *inboundMessageIdentity, m *inboundMessageFacts) { o.Workspace = "" }},
		{"missing message workspace", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Workspace = "" }},
		{"both workspaces missing", func(o *inboundMessageIdentity, m *inboundMessageFacts) { o.Workspace, m.Workspace = "", "" }},
		{"foreign workspace", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Workspace = "workspace-b" }},
		{"foreign workspace and matching foreign root", func(o *inboundMessageIdentity, m *inboundMessageFacts) {
			m.Workspace, m.Kind, m.Root = "workspace-b", inboundReply, inboundAddressRoot()
			m.Root.Workspace = m.Workspace
		}},
		{"missing configured app", func(o *inboundMessageIdentity, m *inboundMessageFacts) { o.Author.AppID = "" }},
		{"missing configured bot", func(o *inboundMessageIdentity, m *inboundMessageFacts) { o.Author.BotID = "" }},
		{"empty author", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author = inboundAuthorProvenance{} }},
		{"missing author ID", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author.AuthorID = "" }},
		{"no provenance", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author.Human = false }},
		{"human with app", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author.AppID = "other-app" }},
		{"human with bot", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author.BotID = "other-bot" }},
		{"human and bot", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author.Bot = true }},
		{"human and webhook", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Author.IncomingWebhook = true }},
		{"service", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Service = true }},
		{"missing channel", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Channel = "" }},
		{"missing message ID", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.ID = "" }},
		{"unknown kind", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Kind = 0 }},
		{"unsupported kind", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Kind = 255 }},
		{"channel post with root", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Root = inboundAddressRoot() }},
		{"reply without root", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Kind = inboundReply }},
		{"broadcast without root", func(o *inboundMessageIdentity, m *inboundMessageFacts) { m.Kind = inboundReplyBroadcast }},
	}
	for _, kind := range []inboundMessageKind{inboundReply, inboundReplyBroadcast, inboundEdit, inboundDelete} {
		for _, field := range []string{"valid root", "no root", "missing workspace", "foreign workspace", "missing channel", "foreign channel", "missing ID"} {
			if (kind == inboundReply || kind == inboundReplyBroadcast) && field == "valid root" {
				continue
			}
			cases = append(cases, struct {
				name   string
				change func(*inboundMessageIdentity, *inboundMessageFacts)
			}{fmt.Sprintf("kind=%d/%s", kind, field), func(o *inboundMessageIdentity, m *inboundMessageFacts) {
				m.Kind, m.Root = kind, inboundAddressRoot()
				switch field {
				case "no root":
					m.Root = nil
				case "missing workspace":
					m.Root.Workspace = ""
				case "foreign workspace":
					m.Root.Workspace = "workspace-b"
				case "missing channel":
					m.Root.Channel = ""
				case "foreign channel":
					m.Root.Channel = "channel-b"
				case "missing ID":
					m.Root.ID = ""
				}
			}})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			own, m := inboundMessageExample()
			tc.change(&own, &m)
			got, deliver, err := constructInboundMessage(own, m)
			if deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
				t.Fatalf("unsafe facts produced %#v, %t, %v", got, deliver, err)
			}
		})
	}
}

func TestConstructInboundMessageRefusesAutomation(t *testing.T) {
	for _, webhook := range []bool{false, true} {
		for _, refusal := range []string{"external bot", "own app", "own bot", "missing app", "missing author", "bot and webhook", "all provenance", "service", "missing bot"} {
			if webhook && (refusal == "external bot" || refusal == "missing bot") {
				continue // Webhooks may omit bot identity; both positive branches are tested above.
			}
			t.Run(fmt.Sprintf("webhook=%t/%s", webhook, refusal), func(t *testing.T) {
				own, m := inboundMessageExample()
				m.Author = inboundAuthorProvenance{AuthorID: "opaque/automation", AppID: "other-app", BotID: "other-bot", Bot: !webhook, IncomingWebhook: webhook}
				switch refusal {
				case "own app":
					m.Author.AppID = own.Author.AppID
				case "own bot":
					m.Author.BotID = own.Author.BotID
				case "missing app":
					m.Author.AppID = ""
				case "missing author":
					m.Author.AuthorID = ""
				case "bot and webhook":
					m.Author.Bot, m.Author.IncomingWebhook = true, true
				case "all provenance":
					m.Author.Human, m.Author.Bot, m.Author.IncomingWebhook = true, true, true
				case "service":
					m.Service = true
				case "missing bot":
					m.Author.BotID = ""
				}
				got, deliver, err := constructInboundMessage(own, m)
				if deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
					t.Fatalf("automation produced %#v, %t, %v", got, deliver, err)
				}
			})
		}
	}
}
