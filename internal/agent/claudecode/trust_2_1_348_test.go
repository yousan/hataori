package claudecode

import (
	"slices"
	"strings"
	"testing"
)

// Claude Code 2.1.348 (#2597) moves the folder-trust dialog's "Security
// guide" to a line of its own below "Files here can run code and change
// settings without asking.", and writes its link out after it. The
// captures are every scenario of TestLiveTrustFiles and TestLiveFolderTrust,
// replayed as for 2.1.346.
func TestTrustDialogsOf2_1_348(t *testing.T) {
	replayLiveTrustRuns(t, "2.1.348", 50)
}

// Only the guide line as 2.1.348 draws it is read: the captured dialog with
// that line changed is not the dialog.
func TestGuideLineOf2_1_348(t *testing.T) {
	captured, dir := capturedDialog(t, "2.1.348", "trust_hooks_allowed")
	guide := slices.IndexFunc(captured, func(l screenLine) bool { return strings.HasPrefix(strings.TrimSpace(l.text), trustGuide+":") })
	if guide < 1 || strings.TrimSpace(captured[guide-1].text) != trustFilesRun {
		t.Fatalf("the captured dialog has no guide line below %q: %+v", trustFilesRun, captured)
	}
	const link = "https://code.claude.com/docs/en/security"
	for _, tc := range []struct {
		line string
		ok   bool
	}{
		{" " + trustGuide + ": " + link, true},
		{" " + trustGuide, true}, // as 2.1.346 drew it, alone below the sentence
		{" " + trustGuide + ": https://example.com/security", false},
		{" " + trustGuide + ": " + link + " x", false},
		{" " + trustGuide + " " + link, false},
		{" " + link, false},
	} {
		screen := slices.Concat(captured[:guide], []screenLine{{text: tc.line}}, captured[guide+1:])
		_, _, files, ok := trustDialog(screen, dir)
		if ok != tc.ok || ok && !slices.Equal(files, []string{".claude/settings.json"}) {
			t.Errorf("%q: read %v, files %q; want read %v", tc.line, ok, files, tc.ok)
		}
	}
}
