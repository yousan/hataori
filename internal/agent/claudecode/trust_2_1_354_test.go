package claudecode

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// Claude Code 2.1.353 (#3023) and 2.1.354 (#3037) draw a folder-trust dialog
// that names no files: the codec answers it by what the launch found in the
// workspace (found.go). TestLiveTrustFiles and TestLiveFolderTrust ran the
// codec against the real CLI, the launch looking at each case's workspace,
// and recorded what the codec did. Each capture is replayed with the spec of
// its case and what findLoads finds in a workspace made with the case's
// files, and must give the same keys and events.
func TestTrustDialogsOf2_1_353(t *testing.T) {
	replayTerseTrustRuns(t, "2.1.353", 50)
}

func TestTrustDialogsOf2_1_354(t *testing.T) {
	replayTerseTrustRuns(t, "2.1.354", 50)
}

// replayTerseTrustRuns replays every trust_* capture of version, of which
// there are at least, as TestTrustDialogsOf2_1_354 says. The trust_mcp_*
// captures are replayed by TestMCPServerDialogFailsTheStart.
func replayTerseTrustRuns(t *testing.T, version string, least int) {
	dirs, err := filepath.Glob(filepath.Join("testdata", version, "trust_*"))
	if err != nil || len(dirs) < least {
		t.Fatalf("captures %v: %v", dirs, err)
	}
	cases := map[string]liveTrustCase{"trust_answered": {name: "trust_answered", files: map[string]string{"README": "hello\n"}, answered: true}}
	for _, tc := range liveTrustCases() {
		cases[tc.name] = tc
	}
	keyNames := map[string]string{`"\x1b[B"`: "down", `"\r"`: "enter"}
	for _, d := range dirs {
		name := filepath.Base(d)
		if _, err := os.Stat(filepath.Join(d, "metadata.json")); err == nil {
			continue // no-input captures: TestTerseHomeDialogNeverAnswered
		}
		if strings.HasPrefix(name, "trust_mcp_") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			tc, ok := cases[name]
			if !ok {
				t.Fatalf("no case of TestLiveTrustFiles is named %s", name)
			}
			var wantKeys []string
			for _, l := range recordedLines(t, filepath.Join(d, "keys.txt")) {
				k, ok := keyNames[l[strings.Index(l, ": ")+2:]]
				if !ok {
					t.Fatalf("a key of the capture the test does not know: %s", l)
				}
				wantKeys = append(wantKeys, k)
			}
			if (len(wantKeys) > 0) != tc.answered && !tc.ignored {
				t.Fatalf("keys %q recorded for a case answered %t", wantKeys, tc.answered)
			}
			recorded := recordedLines(t, filepath.Join(d, "events.txt"))
			spec := tc.spec
			spec.Found = findLoads(workspaceOf(t, tc.files))
			keys, events := replayTrustOf(t, version, name, spec)
			if keys != strings.Join(wantKeys, " ") {
				t.Fatalf("keys %q; the live run sent %q", keys, wantKeys)
			}
			if len(events) != len(recorded) {
				t.Fatalf("events %+v; the live run recorded %q", events, recorded)
			}
			for i, e := range events {
				if e.Kind != agent.SessionEnded || e.Reason != agent.BlockedAtStart ||
					!strings.HasSuffix(recorded[i], fmt.Sprintf("%s %q %q", describe(e), e.Reason, e.Text)) {
					t.Fatalf("event %+v; the live run recorded %q", e, recorded[i])
				}
			}
			// Without what the launch found, as for a session on another
			// machine, the dialog is never answered.
			spec.Found = nil
			keys, events = replayTrustOf(t, version, name, spec)
			if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart || len(events[0].Trust) != 0 ||
				!strings.Contains(events[0].Text, "could not look at the workspace") {
				t.Fatalf("not found: keys %q events %+v; want an immediate refusal", keys, events)
			}
		})
	}
}

// workspaceOf makes a workspace that holds files, by their paths in it.
func workspaceOf(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for p, body := range files {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The home folder's dialog of 2.1.354 (TestCollectNoKeyTrust) is refused at
// once, whatever the launch found and the spec trusts.
func TestTerseHomeDialogNeverAnswered(t *testing.T) {
	all := []string{".claude/skills", ".claude/agents", ".claude/commands", ".claude/settings.json", ".claude/settings.local.json", ".mcp.json"}
	for _, capture := range []string{"trust_home", "trust_home_settings", "trust_home_command_hooks"} {
		for _, spec := range []agent.Spec{{}, {TrustFiles: all}, {Confine: &agent.Confinement{}}, {NoProjectSettings: true}} {
			for _, found := range []*agent.Found{nil, {}, {Loads: all}} {
				spec.Found = found
				keys, events := replayTrustOf(t, "2.1.354", capture, spec)
				if keys != "" || len(events) != 1 || events[0].Reason != agent.BlockedAtStart || len(events[0].Trust) != 0 ||
					!strings.Contains(strings.Split(events[0].Text, "\n")[0], "home-folder") {
					t.Fatalf("%s %+v: keys %q events %+v; want immediate home-folder refusal", capture, spec, keys, events)
				}
			}
		}
	}
}

// The dialog of 2.1.354 for a workspace whose commands declare hooks
// (TestCollectNoKeyTrust): answered only when the launch found nothing the
// spec does not trust exactly.
func TestTerseDialogByWhatTheLaunchFound(t *testing.T) {
	trust := func(files ...string) agent.Spec { return agent.Spec{TrustFiles: files} }
	for i, tc := range []struct {
		capture string
		spec    agent.Spec
		loads   []string
		keys    string // "" when refused
		trust   []string
	}{
		{"trust_command_hooks", agent.Spec{}, nil, "down", nil},
		{"trust_command_hooks", agent.Spec{}, []string{".claude/commands"}, "", nil},
		{"trust_command_hooks", trust(".claude/commands"), []string{".claude/commands"}, "down", nil},
		{"trust_command_hooks", agent.Spec{Confine: &agent.Confinement{}}, []string{".claude/commands"}, "", nil},
		{"trust_command_hooks", agent.Spec{NoProjectSettings: true}, []string{".claude/commands"}, "", nil},
		{"trust_command_hooks_settings", trust(".claude/commands"), []string{".claude/settings.json", ".claude/commands"}, "", nil},
		{"trust_command_hooks_settings", trust(".claude/commands", ".claude/settings.json"), []string{".claude/settings.json", ".claude/commands"}, "down", nil},
		{"trust_command_hooks_settings", trust(".claude/commands", ".claude/settings.json", ".mcp.json"), []string{".claude/settings.json", ".mcp.json", ".claude/commands"}, "", nil},
		// Files alone, as the dialogs up to 2.1.352 named them.
		{"trust_command_hooks_settings", agent.Spec{}, []string{".claude/settings.json"}, "", []string{".claude/settings.json"}},
		{"trust_command_hooks_settings", trust(".claude/settings.json"), []string{".claude/settings.json"}, "down", nil},
		{"trust_command_hooks_settings", agent.Spec{Confine: &agent.Confinement{}}, []string{".claude/settings.json", ".mcp.json"}, "down", nil},
		{"trust_command_hooks_settings", agent.Spec{NoProjectSettings: true}, []string{".claude/settings.json", ".claude/settings.local.json"}, "down", nil},
		{"trust_command_hooks_settings", agent.Spec{NoProjectSettings: true}, []string{".claude/settings.json", ".mcp.json"}, "", []string{".claude/settings.json", ".mcp.json"}},
	} {
		tc.spec.Found = &agent.Found{Loads: tc.loads}
		keys, events := replayTrustOf(t, "2.1.354", tc.capture, tc.spec)
		if keys != tc.keys {
			t.Fatalf("%d: keys %q, want %q; events %+v", i, keys, tc.keys, events)
		}
		if tc.keys != "" {
			if len(events) != 0 {
				t.Fatalf("%d: events %+v, want none", i, events)
			}
			continue
		}
		if len(events) != 1 || events[0].Reason != agent.BlockedAtStart || !slices.Equal(events[0].Trust, tc.trust) {
			t.Fatalf("%d: events %+v, want a refusal naming %q", i, events, tc.trust)
		}
		for _, l := range tc.loads {
			if !strings.Contains(strings.Split(events[0].Text, "\n")[0], l) && !slices.Contains(tc.spec.TrustFiles, l) {
				t.Fatalf("%d: %q does not name %s", i, events[0].Text, l)
			}
		}
		if !strings.Contains(events[0].Text, "\n> Files here can run code without asking.") {
			t.Fatalf("%d: %q does not quote the dialog", i, events[0].Text)
		}
	}
}
