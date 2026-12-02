package discord

import (
	"github.com/yousan/hataori/internal/surface"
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

// Keep a report offer in one editable message. Refuse explicitly before any
// network call when a lossless inline rendering cannot fit.
func (d *Driver) renderLinks(m surface.Message) (surface.Message, error) {
	hadLinks := len(m.Links) > 0
	links := m.Links
	m.Links = nil
	for _, link := range links {
		if utf8.RuneCountInString(link.URL) <= d.MaxLinkURL() {
			m.Links = append(m.Links, link)
		} else {
			m.Text += "\n" + link.Label + ": <" + link.URL + ">"
		}
	}
	if hadLinks && length(m.Text) > maxText {
		return surface.Message{}, refusal("post", "the complete report and link exceed the 2000-character message limit; use hataori report to obtain the complete draft and URL locally")
	}
	return m, nil
}
