package claudecode

import (
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// Claude Code 2.1.341 writes the dialog's footer in lower case, "enter to
// confirm · esc to cancel" (#2177); the rest of the dialog is the earlier
// text. Its dialog at capture.py's 160 columns, never answered, gets the
// move toward yes as the earlier ones do.
func TestTrustDialogWithTheLowercaseFooter(t *testing.T) {
	for _, version := range []string{"2.1.322", "2.1.341"} {
		t.Run(version, func(t *testing.T) {
			c := screenCodec(trustDir)
			got, now := settle(c, readScreen(t, "testdata/"+version+"/trust/terminal.raw"), time.Now())
			if got != "down" {
				t.Fatalf("keys %q for the dialog, want down", got)
			}
			if got, _ := settle(c, []byte("\x1b[?25l"), now); got != "" {
				t.Fatalf("a second key %q before the cursor moved", got)
			}
		})
	}
}

// A real 2.1.341 start at the session host's 80 columns, answered by the
// codec itself (TestLiveFolderTrust): the dialog and the CLI's questions to
// the terminal, then the choices redrawn with the cursor on yes. One move,
// then Enter, and the codec does not end the start itself. The CLI then ran
// SessionStart (hooks/01-SessionStart.json); without the answer the runner
// would have ended the start as blocked at start when it timed out.
func TestTrustDialogAnswered2_1_341(t *testing.T) {
	keys, events := replayTrustOf(t, "2.1.341", "trust_answered", agent.Spec{})
	if keys != "down enter" || len(events) != 0 {
		t.Fatalf("keys %q, events %+v; want down enter and no event", keys, events)
	}
}
