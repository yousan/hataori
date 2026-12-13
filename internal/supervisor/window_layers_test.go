package supervisor

import (
	"strings"
	"testing"
)

func TestWindowPaceConfigLayer(t *testing.T) {
	if got := ConfigLayer(Scope{}, nil); strings.Contains(got, "window_pace") {
		t.Fatal("off changed instructions", got)
	}
	got := ConfigLayer(Scope{WindowPolicy: WindowPolicy{Enabled: true, Margin: 4.9, Stop: 97.5}}, nil)
	for _, text := range []string{"window_pace: true", "window_margin: 4.9", "window_stop: 97.5%", "Other budgets and permissions still apply", "Accepted deferred instructions and receipts remain valid", "recheck time"} {
		if !strings.Contains(got, text) {
			t.Fatal("missing configured boundary", text, got)
		}
	}
}
