package discord

import "github.com/yousan/hataori/internal/surface"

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
