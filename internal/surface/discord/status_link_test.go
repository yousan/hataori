package discord

import (
	"github.com/yousan/hataori/internal/surface"
	"strings"
	"testing"
)

func TestStatusLinkUsesNavigationOrCompleteLocalText(t *testing.T) {
	for _, base := range []string{"https://dash.example.com/?thread=1", "http://localhost:1234/?thread=1"} {
		m, err := new(Driver).renderLinks(surface.Message{Text: "Now: Thinking", Choices: []surface.Choice{{Label: "Stop", Token: "stop"}}, Links: []surface.Link{{Label: "Live terminal", URL: base}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := messageComponents(m); err != nil {
			t.Fatalf("navigation prevents card delivery: %v", err)
		}
		if strings.HasPrefix(base, "http:") && (len(m.Links) != 0 || !strings.Contains(m.Text, "Live terminal: <"+base+">")) {
			t.Fatalf("missing complete local link: %+v", m)
		}
	}
}
