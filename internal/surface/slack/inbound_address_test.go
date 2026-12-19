package slack

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized domain facts, not invented Slack service payloads.
func inboundAddressExample() inboundAddressMessage {
	return inboundAddressMessage{
		Workspace: "workspace-a",
		Channel:   "channel-a",
		ID:        "opaque:000123.4567890123456789/message",
		Kind:      inboundChannelPost,
		Author:    surface.Author{Kind: surface.Webhook, ID: "other-app", Name: "service @hataori"},
		Text:      "<@hataori> direct message: thread renamed & <literal>\nunchanged",
	}
}

func inboundAddressRoot() *inboundThreadRoot {
	return &inboundThreadRoot{Workspace: "workspace-a", Channel: "channel-a", ID: "root:000001.0000000000000001"}
}

func TestInboundAddressProjection(t *testing.T) {
	for _, kind := range []inboundMessageKind{inboundChannelPost, inboundReply, inboundReplyBroadcast} {
		for _, direct := range []bool{false, true} {
			for _, service := range []bool{false, true} {
				t.Run(fmt.Sprintf("kind=%d/direct=%t/service=%t", kind, direct, service), func(t *testing.T) {
					m := inboundAddressExample()
					m.Kind, m.Direct, m.Service = kind, direct, service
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
					got, deliver, err := projectInboundAddress(m)
					want := surface.Inbound{
						Ref:     surface.MessageRef{Conv: conv, ID: m.ID},
						Author:  m.Author,
						Text:    m.Text,
						Direct:  direct,
						Service: service,
					}
					// Whole-value equality also proves no call/mention, reply target,
					// time, cursor or other authority-relevant fact was invented.
					if err != nil || !deliver || !reflect.DeepEqual(got, want) {
						t.Fatalf("projection = %#v, %t, %v; want %#v", got, deliver, err, want)
					}
					if !reflect.DeepEqual(m, before) || (m.Root != nil && *m.Root != rootBefore) {
						t.Fatal("projection changed caller facts")
					}
				})
			}
		}
	}
}

func TestInboundAddressSuppressesMutations(t *testing.T) {
	for _, kind := range []inboundMessageKind{inboundEdit, inboundDelete} {
		for _, root := range []*inboundThreadRoot{nil, inboundAddressRoot()} {
			m := inboundAddressExample()
			m.Kind, m.Root = kind, root
			m.Direct, m.Service = true, true
			got, deliver, err := projectInboundAddress(m)
			if err != nil || deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
				t.Fatalf("mutation kind=%d root=%v produced %#v, %t, %v", kind, root, got, deliver, err)
			}
		}
	}
}

// A missing author is unproven provenance. Its zero value is a Person with no
// ID, which must never become input (issue #1828).
func TestInboundAddressRefusesAuthorWithoutIdentity(t *testing.T) {
	authors := []struct {
		name   string
		author surface.Author
	}{
		{"zero author", surface.Author{}},
		{"person without id", surface.Author{Kind: surface.Person, Name: "someone"}},
		{"bot without id", surface.Author{Kind: surface.Bot}},
		{"webhook without id", surface.Author{Kind: surface.Webhook, Name: "service"}},
	}
	for _, kind := range []inboundMessageKind{inboundChannelPost, inboundReply, inboundReplyBroadcast} {
		for _, a := range authors {
			t.Run(fmt.Sprintf("kind=%d/%s", kind, a.name), func(t *testing.T) {
				m := inboundAddressExample()
				m.Kind, m.Author = kind, a.author
				if kind != inboundChannelPost {
					m.Root = inboundAddressRoot()
				}
				got, deliver, err := projectInboundAddress(m)
				if err == nil || deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
					t.Fatalf("author %#v produced %#v, %t, %v", a.author, got, deliver, err)
				}
			})
		}
	}
}

func TestInboundAddressRefusesIncompleteOrAmbiguousFacts(t *testing.T) {
	cases := []struct {
		name   string
		change func(*inboundAddressMessage)
	}{
		{"missing workspace", func(m *inboundAddressMessage) { m.Workspace = "" }},
		{"missing channel", func(m *inboundAddressMessage) { m.Channel = "" }},
		{"missing message", func(m *inboundAddressMessage) { m.ID = "" }},
		{"unknown kind", func(m *inboundAddressMessage) { m.Kind = 0 }},
		{"unsupported kind", func(m *inboundAddressMessage) { m.Kind = 255 }},
		{"channel with root", func(m *inboundAddressMessage) { m.Root = inboundAddressRoot() }},
		{"reply without root", func(m *inboundAddressMessage) { m.Kind = inboundReply }},
		{"broadcast without root", func(m *inboundAddressMessage) { m.Kind = inboundReplyBroadcast }},
	}
	for _, kind := range []inboundMessageKind{inboundReply, inboundReplyBroadcast, inboundEdit, inboundDelete} {
		for _, field := range []string{"missing workspace", "foreign workspace", "missing channel", "foreign channel", "missing root"} {
			cases = append(cases, struct {
				name   string
				change func(*inboundAddressMessage)
			}{fmt.Sprintf("kind=%d/%s", kind, field), func(m *inboundAddressMessage) {
				m.Kind, m.Root = kind, inboundAddressRoot()
				switch field {
				case "missing workspace":
					m.Root.Workspace = ""
				case "foreign workspace":
					m.Root.Workspace = "workspace-b"
				case "missing channel":
					m.Root.Channel = ""
				case "foreign channel":
					m.Root.Channel = "channel-b"
				case "missing root":
					m.Root.ID = ""
				}
			}})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := inboundAddressExample()
			tc.change(&m)
			got, deliver, err := projectInboundAddress(m)
			if err == nil || deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
				t.Fatalf("invalid facts produced %#v, %t, %v", got, deliver, err)
			}
		})
	}
}

// A root message projected as a reply inside its own thread would attribute
// the parent as thread input (issue #2383). A different bound root still
// projects with its exact identity, text and flags.
func TestInboundAddressRefusesReplyThatIsItsOwnRoot(t *testing.T) {
	for _, kind := range []inboundMessageKind{inboundReply, inboundReplyBroadcast} {
		t.Run(fmt.Sprintf("kind=%d/own root", kind), func(t *testing.T) {
			m := inboundAddressExample()
			m.Kind, m.Direct, m.Service = kind, true, true
			m.Root = inboundAddressRoot()
			m.Root.ID = m.ID
			got, deliver, err := projectInboundAddress(m)
			if err == nil || deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
				t.Fatalf("own-root reply produced %#v, %t, %v", got, deliver, err)
			}
		})
		t.Run(fmt.Sprintf("kind=%d/different root", kind), func(t *testing.T) {
			m := inboundAddressExample()
			m.Kind, m.Direct, m.Service = kind, true, true
			m.Root = inboundAddressRoot()
			got, deliver, err := projectInboundAddress(m)
			want := surface.Inbound{
				Ref:     surface.MessageRef{Conv: surface.Conversation{Channel: m.Channel, Thread: m.Root.ID}, ID: m.ID},
				Author:  m.Author,
				Text:    m.Text,
				Direct:  true,
				Service: true,
			}
			if err != nil || !deliver || !reflect.DeepEqual(got, want) {
				t.Fatalf("reply to a different root = %#v, %t, %v; want %#v", got, deliver, err, want)
			}
		})
	}
}
