package supervisor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/runner"
)

// Check the instructions delivered by the real confined-launch path, not a
// second decision function or a fake model's scripted answer. The independent
// scenario review in docs/notes/supervisor-completion-authority.md assesses
// their meaning; source coverage does not prove that a model will obey them.
func TestCompletionAuthorityInstructionsReachLaunch(t *testing.T) {
	var log bytes.Buffer
	s, tokens := layerSessions(t, &log)
	svThread(t, s.Core)
	scope := s.Scopes["c1"]
	scope.Autonomy = Act
	scope.Instructions = "Keep each task's accepted completion contract. No deployment or public release/tag is authorized."
	s.Scopes["c1"] = scope
	dir := t.TempDir()
	const rules = "Done means reviewed merge, full final-head CI, actual-main CI, and issue closure. Preserve explicit provider review and task-level authority gates."
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	launch, err := s.Confine(context.Background(), runner.ConfinedLaunch{
		Session: 1, Thread: 1, Scope: "c1", StateDir: t.TempDir(), Dir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Your tool limits do not revoke a worker's existing delegated authority.",
		"including an explicit standing channel instruction",
		"A restriction on deployment or public release/tagging does not itself prohibit an already-authorized reviewed merge.",
		"Keep explicit task-level no-merge holds",
		"Missing or genuinely ambiguous authority is not permission",
		"provider-specific review requirements, ownership/integration conditions, budgets, and final-head and actual-main CI requirements",
		"continue with the same owning worker through the remaining completion steps",
		"correct only that contradiction using the accepted authority",
		scope.Instructions, rules,
		"You cannot write to a forge, run a command, or deploy.",
	} {
		if !strings.Contains(launch.Instructions, want) {
			t.Errorf("launch instructions lack %q", want)
		}
	}
	if !strings.HasPrefix(launch.Instructions, Layer+"\n\n# The config's layer\n") {
		t.Fatal("the built-in role is not the first instruction layer")
	}
	if len(tokens.bound) != 1 || !reflect.DeepEqual(tokens.bound[0], s.APIOf("c1", 1, Act)) {
		t.Fatal("completion instructions changed the supervisor's tool authority")
	}
}
