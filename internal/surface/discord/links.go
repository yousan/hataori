package discord

import (
	"context"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/yousan/hataori/internal/surface"
	"net"
	"net/url"
	"strings"
	"unicode/utf8"
)

// The service limits navigation button URLs to 512 characters.
func (*Driver) MaxLinkURL() int { return 512 }

func messageComponents(m surface.Message) ([]map[string]any, error) {
	rows, err := components(m.Choices, m.Multi)
	if err != nil {
		return nil, err
	}
	if len(m.Links) > 5 || len(rows)+len(m.Links) > 5 {
		return nil, refusal("post", "too many link buttons")
	}
	for _, l := range m.Links {
		u, err := url.Parse(l.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || utf8.RuneCountInString(l.URL) > 512 || strings.TrimSpace(l.Label) == "" {
			return nil, refusal("post", "invalid link button")
		}
		rows = append(rows, map[string]any{"type": 1, "components": []map[string]any{{"type": 2, "style": 5, "label": cutRunes(l.Label, maxButtonLabel), "url": l.URL}}})
	}
	return rows, nil
}

// Keep a report offer in one editable message. Oversized inline content is
// carried in a complete downloadable text attachment by Post/Edit.
func (d *Driver) renderLinks(m surface.Message) (surface.Message, error) {
	original := m
	hadLinks := len(m.Links) > 0
	links := m.Links
	m.Links = nil
	for _, link := range links {
		// Discord's link buttons require HTTPS. A configured loopback dashboard
		// uses HTTP; keep its complete navigation URL in text instead.
		u, err := url.Parse(link.URL)
		localHTTP := err == nil && u.Scheme == "http" && u.User == nil && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
		if !localHTTP && utf8.RuneCountInString(link.URL) <= d.MaxLinkURL() {
			m.Links = append(m.Links, link)
		} else {
			m.Text += "\n" + link.Label + ": <" + link.URL + ">"
		}
	}
	if (hadLinks || m.AttachmentNotice != "" || m.AttachmentText != "") && length(m.Text) > maxText {
		return surface.Message{}, &linkOverflow{message: original}
	}
	return m, nil
}

// linkOverflow contains only the caller-provided draft; it never reads files.
type linkOverflow struct{ message surface.Message }

func (*linkOverflow) Error() string {
	return "complete draft exceeds the 2000 UTF-16 code-unit message limit; download the complete draft attachment"
}

func (d *Driver) linkFile(ctx context.Context, conv surface.Conversation, key, editID string, overflow *linkOverflow) (surface.MessageRef, error) {
	m := overflow.message
	if len(m.Files) > 0 || m.ReplyTo != nil {
		return surface.MessageRef{}, refusal("report attachment", "complete report attachment cannot replace files or a reply")
	}
	text := m.Text
	for _, l := range m.Links {
		text += "\n" + l.Label + ": <" + l.URL + ">"
	}
	rows, err := components(m.Choices, m.Multi)
	if err != nil {
		return surface.MessageRef{}, err
	}
	ch, err := target(conv)
	if err != nil {
		return surface.MessageRef{}, err
	}
	body := map[string]any{
		"content":    "The complete draft and URL exceed Discord's 2000 UTF-16 code-unit message limit. Download report-draft.txt for the complete text. This download is private; review it before sharing. If you request a summary, recent thread events go to your configured agent and use your agent quota. Nothing is submitted automatically.",
		"components": rows, "allowed_mentions": map[string]any{"parse": []string{}}, "flags": 4,
		"attachments": []map[string]any{{"id": 0, "filename": "report-draft.txt"}},
	}
	if m.AttachmentNotice != "" {
		body["content"] = m.AttachmentNotice + "\nDownload report-draft.txt for the complete report."
	}
	if m.AttachmentText != "" {
		body["content"] = m.AttachmentText
	}
	route := rest.CreateMessage.Compile(nil, ch)
	if editID != "" {
		id, err := parseID("message", editID)
		if err != nil {
			return surface.MessageRef{}, err
		}
		route = rest.UpdateMessage.Compile(nil, ch, id)
	} else if key != "" {
		body["nonce"] = nonce(key, 0)
		body["enforce_nonce"] = true
	}
	payload, err := discord.PayloadWithFiles(body, discord.NewFile("report-draft.txt", "", strings.NewReader(text)))
	if err != nil {
		return surface.MessageRef{}, err
	}
	var out wireMessage
	if err := d.client.Do(route, payload, &out, rest.WithCtx(ctx)); err != nil {
		return surface.MessageRef{}, wrap("report attachment", err)
	}
	if editID != "" {
		return surface.MessageRef{Conv: conv, ID: editID}, nil
	}
	return surface.MessageRef{Conv: conv, ID: out.ID.String()}, nil
}
