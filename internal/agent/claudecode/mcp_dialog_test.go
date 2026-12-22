package claudecode

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// The MCP server dialog (#2254): after the folder-trust dialog that names
// .mcp.json is answered, Claude Code 2.1.341 (and 2.1.346, #2277, 2.1.347,
// #2535, 2.1.348, #2597, 2.1.351, #2723, 2.1.352, #2928, 2.1.353, #3023, and
// 2.1.354, #3037) asks which of its servers to use. The codec answers the trust dialog as before, presses no key on the
// MCP server dialog, and ends the start as soon as the dialog has settled,
// naming it: not on the start timeout.
func TestMCPServerDialogFailsTheStart(t *testing.T) {
	for _, tc := range []struct {
		version string
		capture string
		dialog  string // the screen that draws the MCP server dialog
	}{
		{"2.1.341", "trust_mcp_one", "screen-09.raw"},
		{"2.1.341", "trust_mcp_three", "screen-12.raw"},
		{"2.1.346", "trust_mcp_one", "screen-14.raw"},
		{"2.1.346", "trust_mcp_three", "screen-15.raw"},
		{"2.1.347", "trust_mcp_one", "screen-11.raw"},
		{"2.1.347", "trust_mcp_three", "screen-12.raw"},
		{"2.1.348", "trust_mcp_one", "screen-12.raw"},
		{"2.1.348", "trust_mcp_three", "screen-14.raw"},
		{"2.1.351", "trust_mcp_one", "screen-11.raw"},
		{"2.1.351", "trust_mcp_three", "screen-13.raw"},
		{"2.1.352", "trust_mcp_one", "screen-13.raw"},
		{"2.1.352", "trust_mcp_three", "screen-11.raw"},
		{"2.1.353", "trust_mcp_one", "screen-14.raw"},
		{"2.1.353", "trust_mcp_three", "screen-14.raw"},
		{"2.1.354", "trust_mcp_one", "screen-11.raw"},
		{"2.1.354", "trust_mcp_three", "screen-11.raw"},
	} {
		t.Run(tc.version+"/"+tc.capture, func(t *testing.T) {
			// What the launch found, for the dialog of 2.1.353, which names
			// nothing; the dialogs before it name the file themselves.
			spec := agent.Spec{Dir: "/tmp/capture-work/sessions/" + tc.capture, TrustFiles: []string{".mcp.json"},
				Found: &agent.Found{Loads: []string{".mcp.json"}}}
			c := (&Adapter{}).NewCodec(spec).(*codec)
			c.Open()
			chunks, _ := filepath.Glob(filepath.Join("testdata", tc.version, tc.capture, "screen-*.raw"))
			if len(chunks) == 0 {
				t.Fatalf("no screens in %s", tc.capture)
			}
			var all Actions
			var drawn, ended time.Time // when the dialog was drawn, when the start ended
			now := time.Now()
			for _, p := range chunks {
				if filepath.Base(p) == tc.dialog {
					drawn = now
				}
				var keysBefore int
				if !drawn.IsZero() {
					keysBefore = len(all.Keys)
				}
				all = merge(all, c.Decode(agent.Screen, readScreen(t, p)))
				for range 4 {
					now = now.Add(time.Second)
					a := c.Tick(now)
					if len(a.Events) > 0 && ended.IsZero() {
						ended = now
					}
					all = merge(all, a)
				}
				if !drawn.IsZero() && len(all.Keys) != keysBefore {
					t.Fatalf("a key was sent on the MCP server dialog: %q", keysOf(all))
				}
			}
			if drawn.IsZero() {
				t.Fatalf("no %s in %s", tc.dialog, tc.capture)
			}
			if got := keysOf(all); got != "down enter" {
				t.Fatalf("keys %q, want the trust dialog answered (down enter) and nothing after", got)
			}
			if len(all.Events) != 1 {
				t.Fatalf("events %+v, want one", all.Events)
			}
			e := all.Events[0]
			if e.Kind != agent.SessionEnded || e.Reason != agent.BlockedAtStart || len(e.Trust) != 0 {
				t.Fatalf("event %+v, want SessionEnded, blocked at start, with no files to trust", e)
			}
			for _, want := range []string{"MCP server dialog", ".mcp.json", "found in this project"} {
				if !strings.Contains(e.Text, want) {
					t.Errorf("text %q does not hold %q", e.Text, want)
				}
			}
			if ended.Before(drawn) || ended.Sub(drawn) > screenSettle+2*time.Second {
				t.Fatalf("the start ended %v after the dialog was drawn, want within %v", ended.Sub(drawn), screenSettle+2*time.Second)
			}
		})
	}
}

// Without .mcp.json trusted, the start fails at the folder-trust dialog,
// as before: no key, and the event names the file.
func TestMCPServerDialogNotReachedWhenUntrusted(t *testing.T) {
	for _, version := range []string{"2.1.341", "2.1.346", "2.1.347", "2.1.348", "2.1.351", "2.1.352", "2.1.353", "2.1.354"} {
		for _, capture := range []string{"trust_mcp_one", "trust_mcp_three"} {
			keys, events := replayTrustOf(t, version, capture, agent.Spec{Found: &agent.Found{Loads: []string{".mcp.json"}}})
			if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart ||
				len(events[0].Trust) != 1 || events[0].Trust[0] != ".mcp.json" {
				t.Fatalf("%s %s: keys %q events %+v, want no key and the trust dialog blocked on .mcp.json", version, capture, keys, events)
			}
			if strings.Contains(events[0].Text, "MCP server dialog") {
				t.Fatalf("%s %s: text %q names the MCP server dialog", version, capture, events[0].Text)
			}
		}
	}
}

// No other committed screen is read as the MCP server dialog, at any point
// of its capture.
func TestMCPServerDialogOnlyInItsCaptures(t *testing.T) {
	dirs, _ := filepath.Glob("testdata/*/*")
	var read int
	for _, d := range dirs {
		chunks, _ := filepath.Glob(filepath.Join(d, "screen-*.raw"))
		if len(chunks) == 0 {
			chunks, _ = filepath.Glob(filepath.Join(d, "terminal.raw"))
		}
		if len(chunks) == 0 {
			continue
		}
		read++
		mcp := strings.HasPrefix(filepath.Base(d), "trust_mcp_")
		var seen []byte
		var found bool
		for _, p := range chunks {
			seen = append(seen, readScreen(t, p)...)
			screen, ok := renderScreen(seen)
			if ok && mcpServerDialog(screen) {
				found = true
				if !mcp {
					t.Errorf("%s: read as the MCP server dialog", p)
				}
			}
		}
		if mcp && !found {
			t.Errorf("%s: the MCP server dialog not read", d)
		}
	}
	if read < 80 {
		t.Fatalf("only %d captures read", read)
	}
}
