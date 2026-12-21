package discord

import (
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/surface"
)

// confinedParts classifies the entire text before making independent parts.
// Byte limits also bound UTF-16 units; in particular a long address can never
// become a live link merely because the service cuts it at a message boundary.
func (d *Driver) confinedParts(text string, repositories []string, limit int) ([]string, error) {
	parts, err := surface.FormatConfinedLinks(text, repositories, surface.ConfinedLinkLimits{
		Bytes: limit, Runes: limit, Messages: max(1, len(text)),
	}, d.Verbatim)
	if err != nil {
		return nil, refusal("confined post", "%v", err)
	}
	if len(parts) == 0 {
		return []string{""}, nil // attachments can carry an otherwise empty post
	}
	return parts, nil
}

// confinedMessages returns the complete parts of a confined post, the pings
// at the start of the first one, or nil for ordinary output. No part is split
// again: each is one message.
func (d *Driver) confinedMessages(m surface.Message) ([]string, error) {
	if m.Confined == nil {
		return nil, nil
	}
	var pings strings.Builder
	for _, who := range m.Notify {
		fmt.Fprintf(&pings, "<@%s> ", who)
	}
	parts, err := d.confinedParts(m.Text, m.Confined.Repositories, maxText-pings.Len())
	if err != nil {
		return nil, err
	}
	parts[0] = pings.String() + parts[0]
	return parts, nil
}

// confinedEdit returns the text of a confined edit, which stays one message:
// when an allowed address would need a message of its own, it is shown as
// code with the rest.
func (d *Driver) confinedEdit(text string, repositories []string) (string, error) {
	parts, err := d.confinedParts(text, repositories, maxText)
	if err == nil && len(parts) > 1 {
		parts, err = d.confinedParts(text, nil, maxText)
	}
	if err != nil {
		return "", err
	}
	if len(parts) != 1 {
		return "", refusal("edit", "a confined edit needs %d messages, an edit is one", len(parts))
	}
	return parts[0], nil
}
