package claudecode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// Claude Code 2.1.346 (#2277) shows the folder-trust dialogs of earlier
// versions with the lower case footer of 2.1.341 (#2177). TestLiveTrustFiles
// and TestLiveFolderTrust ran the codec against the real CLI and recorded
// what it did with each dialog: the keys it sent (keys.txt) and the event it
// ended the start with (events.txt). Replaying each capture must give the
// same, so a dialog that this version draws in a way the codec cannot read
// shows here, and not as a start that is never answered.
//
// The trust_mcp_* captures stop at the MCP server dialog and are replayed by
// TestMCPServerDialogFailsTheStart instead.
//
// A capture whose dialog the codec answered is replayed with every file
// trusted; one it refused, with none; one it left alone, because the screen
// is not one it knows, with every file trusted too, which must not make it
// answer.
func TestTrustDialogsOf2_1_346(t *testing.T) {
	replayLiveTrustRuns(t, "2.1.346", 41)
}

// replayLiveTrustRuns replays every trust_* capture of version, of which
// there are at least, as TestTrustDialogsOf2_1_346 says.
func replayLiveTrustRuns(t *testing.T, version string, least int) {
	dirs, err := filepath.Glob(filepath.Join("testdata", version, "trust_*"))
	if err != nil || len(dirs) < least {
		t.Fatalf("captures %v: %v", dirs, err)
	}
	keyNames := map[string]string{`"\x1b[B"`: "down", `"\r"`: "enter"}
	for _, d := range dirs {
		name := filepath.Base(d)
		if strings.HasPrefix(name, "trust_dir_hooks_") {
			continue // #855 changes the historical refusal reason; TestDirectoryHooksExactTrust replays these
		}
		if _, err := os.Stat(filepath.Join(d, "metadata.json")); err == nil {
			continue // no-input captures record no keys or events; TestCollectNoKeyTrust and TestDirectoryHooksExactTrust replay them
		}
		if strings.HasPrefix(name, "trust_mcp_") {
			continue // no event is recorded for them; TestMCPServerDialogFailsTheStart replays them
		}
		t.Run(name, func(t *testing.T) {
			var wantKeys []string
			for _, l := range recordedLines(t, filepath.Join(d, "keys.txt")) {
				k, ok := keyNames[l[strings.Index(l, ": ")+2:]]
				if !ok {
					t.Fatalf("a key of the capture the test does not know: %s", l)
				}
				wantKeys = append(wantKeys, k)
			}
			recorded := recordedLines(t, filepath.Join(d, "events.txt"))
			spec := agent.Spec{TrustFiles: []string{".claude/settings.json", ".claude/settings.local.json", ".mcp.json"}}
			if len(recorded) > 0 {
				spec = agent.Spec{}
			}
			keys, events := replayTrustOf(t, version, name, spec)
			if keys != strings.Join(wantKeys, " ") {
				t.Fatalf("keys %q; the live run sent %q", keys, wantKeys)
			}
			if len(events) != len(recorded) {
				t.Fatalf("events %+v; the live run recorded %q", events, recorded)
			}
			for i, e := range events {
				if e.Kind != agent.SessionEnded || e.Reason != agent.BlockedAtStart ||
					!strings.HasSuffix(recorded[i], fmt.Sprintf("%q %q", e.Reason, e.Text)) {
					t.Fatalf("event %+v; the live run recorded %q", e, recorded[i])
				}
			}
		})
	}
}
