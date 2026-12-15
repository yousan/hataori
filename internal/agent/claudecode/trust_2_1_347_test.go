package claudecode

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// Claude Code 2.1.347 (#2535) writes a sentence in front of the folder-trust
// dialog's "Security guide", a warning in bold of what else trusting the
// folder turns on (capabilities), and, below the footer of a dialog taller
// than the terminal, the workspace's path (folderPrefix). The captures are
// every scenario of TestLiveTrustFiles and TestLiveFolderTrust, with the
// trust_adds_* ones for that warning, replayed as for 2.1.346.
func TestTrustDialogsOf2_1_347(t *testing.T) {
	replayLiveTrustRuns(t, "2.1.347", 50)
}

// Only the capabilities warning's known shape is read: known items, in the
// CLI's order, as a list of the CLI's shape, in bold. The captured dialog
// with its warning changed.
func TestCapabilitiesWarningShapes(t *testing.T) {
	captured, dir := capturedDialog(t, "2.1.347", "trust_adds_skills")
	warning := slices.IndexFunc(captured, func(l screenLine) bool { return strings.HasPrefix(l.text, " ⚠") })
	guide := slices.IndexFunc(captured, func(l screenLine) bool { return strings.HasSuffix(l.text, " "+trustGuide) })
	if warning < 0 || guide < warning || captured[warning].weight != bold {
		t.Fatalf("the captured dialog has no warning in bold above the guide: %+v", captured)
	}
	const w = " " + capabilitiesPrefix
	for _, tc := range []struct {
		lines []screenLine
		ok    bool
	}{
		{[]screenLine{inBold(w + "adds skills or plugins")}, true},
		{[]screenLine{inBold(w + "adds agents")}, true},
		{[]screenLine{inBold(w + "adds skills or plugins and adds agents")}, true},
		// The captured dialog names no settings file: what comes from one is not read.
		{[]screenLine{inBold(w + "adds skills or plugins, adds agents, and configures plugins")}, false},
		{[]screenLine{inBold(w + "adds skills or plugins, adds agents, configures plugins,"),
			inBold(" pre-approves MCP servers, and changes where memory is saved")}, false},
		{[]screenLine{inBold(w + "configures plugins")}, false},
		{[]screenLine{inBold(w + "pre-approves MCP servers")}, false},
		{[]screenLine{inBold(w + "changes where memory is saved")}, false},
		{[]screenLine{inBold(w + "adds widgets")}, false},
		{[]screenLine{inBold(w + "adds agents and adds skills or plugins")}, false},
		{[]screenLine{inBold(w + "adds agents and adds agents")}, false},
		{[]screenLine{inBold(w + "adds skills or plugins, adds agents and configures plugins")}, false},
		{[]screenLine{inBold(w + "adds skills or plugins, and adds agents")}, false},
		{[]screenLine{inBold(w + "adds skills or plugins and adds agents and configures plugins")}, false},
		{[]screenLine{inBold(w)}, false},
		{[]screenLine{inBold(w + "adds skills or plugins"), inBold(w + "adds agents")}, false},
		{[]screenLine{{text: w + "adds agents"}}, false},
	} {
		screen := slices.Concat(captured[:warning], tc.lines, []screenLine{{}}, captured[guide:])
		_, _, files, ok := trustDialog(screen, dir)
		if ok != tc.ok || files != nil {
			t.Errorf("%+v: read %v, files %q; want read %v", tc.lines, ok, files, tc.ok)
		}
	}
}

// The workspace's path below the footer of a tall dialog is read only as
// the CLI draws it, and is not quoted in a blocked start's text.
func TestFolderBelowTheFooter(t *testing.T) {
	captured, dir := capturedDialog(t, "2.1.347", "trust_warnings_all_refused")
	last := captured[len(captured)-1]
	if last.text != " "+folderPrefix+" "+dir || last.weight != bold {
		t.Fatalf("the captured dialog's last line is %+v, not the folder", last)
	}
	footer := captured[:len(captured)-1]
	cut := len(dir) / 2
	for _, tc := range []struct {
		name   string
		screen []screenLine
		ok     bool
	}{
		{"captured", captured, true},
		{"without it", footer, true},
		{"wrapped", slices.Concat(footer, []screenLine{inBold(" " + folderPrefix + " " + dir[:cut]), inBold(" " + dir[cut:])}), true},
		{"another folder", slices.Concat(footer, []screenLine{inBold(" " + folderPrefix + " " + dir + "x")}), false},
		{"text below it", slices.Concat(captured, []screenLine{{text: " x"}}), false},
		{"other text", slices.Concat(footer, []screenLine{inBold(" Workspace: " + dir)}), false},
	} {
		if _, _, files, ok := trustDialog(tc.screen, dir); ok != tc.ok {
			t.Errorf("%s: read %v, files %q; want read %v", tc.name, ok, files, tc.ok)
		}
	}
	_, events := replayTrustOf(t, "2.1.347", "trust_warnings_all_refused", agent.Spec{})
	if len(events) != 1 || strings.Contains(events[0].Text, folderPrefix) || strings.Contains(events[0].Text, dir) {
		t.Fatalf("events %+v; want one, without the folder", events)
	}
}

// What the capabilities warning says comes from a settings file is read only
// when the dialog's line about the files names one: the warning alone never
// decides, Spec.TrustFiles decides on the file. Without that line, in the
// dialog of any directory, the codec leaves the dialog unanswered.
func TestSettingsCapabilitiesNeedASettingsFile(t *testing.T) {
	const skills = " " + capabilitiesPrefix + "adds skills or plugins"
	for _, tc := range []struct {
		capture string
		read    func([]screenLine, string) ([]string, bool)
	}{
		{"trust_adds_skills", dialogFiles},
		{"trust_dir_hooks_skills", directoryHookFiles},
	} {
		dir := "/tmp/capture-work/sessions/" + tc.capture
		var captured []screenLine
		var b []byte
		chunks, _ := filepath.Glob(filepath.Join("testdata", "2.1.347", tc.capture, "screen-*.raw"))
		for _, p := range chunks {
			b = append(b, readScreen(t, p)...)
			if screen, ok := renderScreen(b); ok {
				if _, _, _, ok := readTrustDialog(screen, dir, tc.read); ok {
					captured = screen
					break
				}
			}
		}
		warning := slices.IndexFunc(captured, func(l screenLine) bool { return l.text == skills })
		if warning < 0 {
			t.Fatalf("%s: the capture has no %q line: %+v", tc.capture, skills, captured)
		}
		for _, item := range []string{"adds skills or plugins", "configures plugins", "pre-approves MCP servers", "changes where memory is saved"} {
			screen := slices.Clone(captured)
			screen[warning] = inBold(" " + capabilitiesPrefix + item)
			_, _, _, ok := readTrustDialog(screen, dir, tc.read)
			if want := item == "adds skills or plugins"; ok != want {
				t.Errorf("%s: %q read %v; want %v", tc.capture, item, ok, want)
			}
		}
	}
}
