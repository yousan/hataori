package claudecode

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What the launch finds for the dialog of 2.1.353, which names no files
// (found.go): a directory of hooks counts when it may declare them, also
// when findLoads cannot tell; .mcp.json counts in a folder above too. The
// captured cases are in TestTrustDialogsOf2_1_354; these are what no capture
// shows.
func TestFindLoads(t *testing.T) {
	const front = "---\nname: x\ndescription: Does x.\n---\n\nDo x.\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		link  string // a link at .claude/skills/x, to the workspace
		want  []string
	}{
		{"nothing", map[string]string{"README": "x\n"}, "", nil},
		{"plain", map[string]string{".claude/skills/x/SKILL.md": front, ".claude/agents/x.md": front, ".claude/commands/x.md": "Do x.\n"}, "", nil},
		{"hooks in the body", map[string]string{".claude/commands/x.md": front + "Mind the Hooks.\n"}, "", []string{".claude/commands"}},
		{"escaped", map[string]string{".claude/agents/x.md": "---\nname: x\n\"\\x68ooks\": {}\n---\n"}, "", []string{".claude/agents"}},
		{"escaped after a line that starts with dashes", map[string]string{".claude/agents/x.md": "---\nname: x\n---padding: x\n\"\\x68ooks\": {}\n---\n"}, "", []string{".claude/agents"}},
		{"escape in the body after an end with spaces", map[string]string{".claude/agents/x.md": "---\nname: x\n--- \t\r\na\\b\n"}, "", nil},
		{"escape in the body", map[string]string{".claude/agents/x.md": front + "a\\b\n"}, "", nil},
		{"no end of front matter", map[string]string{".claude/agents/x.md": "---\nname: x\na\\b\n"}, "", []string{".claude/agents"}},
		{"too big", map[string]string{".claude/skills/x/SKILL.md": front + strings.Repeat("x", maxHookFileSize)}, "", []string{".claude/skills"}},
		{"a link", map[string]string{".claude/skills/README": "x\n"}, ".claude/skills/x", []string{".claude/skills"}},
		{"a link for the directory", map[string]string{".claude/README": "x\n"}, ".claude/skills", []string{".claude/skills"}},
		{"a file for the directory", map[string]string{".claude/agents": "x\n"}, "", []string{".claude/agents"}},
		{"no directory for the files", map[string]string{".claude": "x\n"}, "", nil},
		{"settings", map[string]string{".claude/settings.local.json": "{}\n", ".mcp.json": "{}\n"}, "", []string{".claude/settings.local.json", ".mcp.json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := workspaceOf(t, tc.files)
			if tc.link != "" {
				if err := os.Symlink(dir, filepath.Join(dir, filepath.FromSlash(tc.link))); err != nil {
					t.Fatal(err)
				}
			}
			if got := findLoads(dir).Loads; !slices.Equal(got, tc.want) {
				t.Fatalf("loads %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("above", func(t *testing.T) {
		above := workspaceOf(t, map[string]string{".mcp.json": "{}\n", "a/b/README": "x\n"})
		if got := findLoads(filepath.Join(above, "a", "b")).Loads; !slices.Equal(got, []string{".mcp.json"}) {
			t.Fatalf("loads %q, want .mcp.json of a folder above", got)
		}
	})
	t.Run("too many", func(t *testing.T) {
		files := map[string]string{}
		for i := range maxHookEntries {
			files[".claude/commands/"+strings.Repeat("x", i%7+1)+"/"+string(rune('a'+i%26))+strings.Repeat("y", i/26)+".md"] = "Do x.\n"
		}
		if got := findLoads(workspaceOf(t, files)).Loads; !slices.Equal(got, []string{".claude/commands"}) {
			t.Fatalf("loads %q, want the directory it cannot tell of", got)
		}
	})
	if findLoads("") != nil || findLoads("relative") != nil {
		t.Fatal("a path that is not absolute was looked at")
	}
}
