package claudecode

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// The advice on what a probe found names the command and what to do (#3054).
func TestAdvice(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "claude")
	ad, err := New([]byte(`{"command": "` + missing + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	h, err := ad.Probe(t.Context(), agent.Spec{})
	if err != nil || h.Installed || h.Unknown {
		t.Fatalf("probe of a missing program: %+v, %v", h, err)
	}
	a := ad.(agent.Advisor)
	if got := a.Advice(h); !strings.Contains(got, missing+" was not found") || !strings.Contains(got, "adapters.claude-code.command") {
		t.Errorf("not installed: %q", got)
	}
	if got := a.Advice(agent.Health{Installed: true}); !strings.Contains(got, "not logged in: open "+missing+" once in a terminal") {
		t.Errorf("not logged in: %q", got)
	}
}
