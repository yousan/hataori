package claudecode

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// On a machine where nobody has finished Claude Code's first-run setup
// (#3054), the codec answers the folder-trust dialog, presses no key on the
// setup, and ends the start there with what to do, not on the start timeout.
func TestFirstRunSetupEndsTheStart(t *testing.T) {
	keys, events := replayTrustOf(t, "first_run", "trust_first_run", agent.Spec{Found: &agent.Found{}})
	if keys != "down enter" {
		t.Errorf("keys %q, want the trust dialog answered and nothing after", keys)
	}
	if len(events) != 1 || events[0].Kind != agent.SessionEnded || events[0].Reason != agent.BlockedAtStart || len(events[0].Trust) != 0 {
		t.Fatalf("events %+v, want one end, blocked at start, with no files to trust", events)
	}
	for _, want := range []string{"first-run setup", "Open claude once in a terminal on the machine that runs hataori", "start a new thread"} {
		if !strings.Contains(events[0].Text, want) {
			t.Errorf("text %q does not hold %q", events[0].Text, want)
		}
	}
}

// Under the theme "Auto (match terminal)", which the first run offers
// first, the CLI asks the terminal for its background colour below the
// folder-trust dialog. The dialog is answered all the same.
func TestTrustDialogUnderTheAutoTheme(t *testing.T) {
	keys, events := replayTrustOf(t, "first_run", "trust_auto_theme", agent.Spec{Found: &agent.Found{}})
	if keys != "down enter" || len(events) != 0 {
		t.Fatalf("keys %q events %+v, want the trust dialog answered", keys, events)
	}
}

// No other committed screen is read as the first-run setup, at any point of
// its capture.
func TestFirstRunScreenOnlyInItsCapture(t *testing.T) {
	dirs, _ := filepath.Glob("testdata/*/*")
	var read, found int
	for _, d := range dirs {
		chunks, _ := filepath.Glob(filepath.Join(d, "screen-*.raw"))
		if len(chunks) == 0 {
			chunks, _ = filepath.Glob(filepath.Join(d, "terminal.raw"))
		}
		if len(chunks) == 0 {
			continue
		}
		read++
		var seen []byte
		for _, p := range chunks {
			seen = append(seen, readScreen(t, p)...)
			if screen, ok := renderScreen(seen); ok && firstRunScreen(screen) {
				if filepath.Base(d) != "trust_first_run" {
					t.Errorf("%s: read as the first-run setup", p)
				}
				found++
			}
		}
	}
	if found == 0 || read < 80 {
		t.Fatalf("the first-run setup read %d times in %d captures", found, read)
	}
}

// Asking for a colour changes nothing shown; setting one, or turning the
// wrapping of lines off, may, and such a screen is not read. Written by hand.
func TestRenderScreenColourQueries(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		ok        bool
	}{
		{"background asked for", "a\x1b]11;?\x07b", true},
		{"background asked for, ended by ST", "a\x1b]11;?\x1b\\b", true},
		{"text colour asked for", "a\x1b]10;?\x07b", true},
		{"background set", "a\x1b]11;#000000\x07b", false},
		{"text colour set", "a\x1b]10;rgb:00/00/00\x07b", false},
		{"asked for, and another set", "a\x1b]10;?;#000000\x07b", false},
		{"no colour named", "a\x1b]11\x07b", false},
		{"a colour of the palette asked for", "a\x1b]4;1;?\x07b", false},
		{"wrapping on", "a\x1b[?7hb", true},
		{"wrapping off", "a\x1b[?7lb", false},
	} {
		screen, ok := renderScreen([]byte(tc.out))
		if ok != tc.ok || ok && (len(screen) != 1 || screen[0].text != "ab") {
			t.Errorf("%s: %+v, %t; want readable %t", tc.name, screen, ok, tc.ok)
		}
	}
}
