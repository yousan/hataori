package claudecode

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yousan/hataori/internal/agent"
)

var _ agent.FirstOpen = (*Adapter)(nil)

// NeverOpened reads what the CLI itself goes by when it decides whether to
// draw its first-run setup: hasCompletedOnboarding in its global config file.
// `auth status` does not tell: with an API key it says logged in before the
// setup was ever drawn. Observed with 2.1.358 on Linux; there the file is
// .claude.json, in CLAUDE_CONFIG_DIR when that is set and in the home
// directory otherwise, and an older .config.json in the configuration
// directory comes before it. A file that cannot be read or has another form
// says nothing.
func (a *Adapter) NeverOpened(spec agent.Spec) bool {
	var home, own string
	for _, kv := range a.loginEnv(spec) {
		if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = v
		}
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			own = v
		}
	}
	files := []string{filepath.Join(own, ".config.json"), filepath.Join(own, ".claude.json")}
	if own == "" {
		if home == "" {
			return false
		}
		files = []string{filepath.Join(home, ".claude", ".config.json"), filepath.Join(home, ".claude.json")}
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var state struct {
			Done bool `json:"hasCompletedOnboarding"`
		}
		return err == nil && json.Unmarshal(b, &state) == nil && !state.Done
	}
	return true
}
