package claudecode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// Each case was tried with Claude Code 2.1.358 (#3052): it drew its first-run
// setup exactly where want is true. The two that cannot be read were not.
func TestNeverOpened(t *testing.T) {
	const done = `{"hasCompletedOnboarding": true}`
	for name, c := range map[string]struct {
		files  map[string]string
		ownDir bool // CLAUDE_CONFIG_DIR is set, to cfg
		want   bool
	}{
		"nothing":                          {nil, false, true},
		"what auth status leaves":          {map[string]string{"home/.claude.json": `{}`}, false, true},
		"a theme only":                     {map[string]string{"home/.claude.json": `{"theme":"dark"}`}, false, true},
		"not finished":                     {map[string]string{"home/.claude.json": `{"hasCompletedOnboarding": false}`}, false, true},
		"finished":                         {map[string]string{"home/.claude.json": done}, false, false},
		"finished, the older file":         {map[string]string{"home/.claude/.config.json": done, "home/.claude.json": `{}`}, false, false},
		"finished, in a directory":         {map[string]string{"cfg/.claude.json": done}, true, false},
		"finished, but not that directory": {map[string]string{"home/.claude.json": done}, true, true},
		"not in the form known":            {map[string]string{"home/.claude.json": `[`}, false, false},
		"not a file":                       {map[string]string{"home/.claude.json/x": ``}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for path, content := range c.files {
				path = filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("HOME", filepath.Join(dir, "home"))
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			if c.ownDir {
				t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "cfg"))
			}
			a, err := New([]byte("{}"))
			if err != nil {
				t.Fatal(err)
			}
			if got := a.(agent.FirstOpen).NeverOpened(agent.Spec{}); got != c.want {
				t.Errorf("NeverOpened is %v, want %v", got, c.want)
			}
		})
	}
}
