package supervisor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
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
	// Tokens intentionally freeze the launch's logical conversation identity;
	// APIOf follows the current one. Compare the complete API with that one
	// explicit provenance difference, rather than dropping the authority check.
	key := ""
	if len(tokens.bound) != 1 || !reflect.DeepEqual(tokens.bound[0], s.apiOf("c1", 1, Act, &key, 1)) {
		t.Fatal("completion instructions changed the supervisor's tool authority")
	}
}

func TestCompletionAuthorityInstructionsPreserveFrozenProvenance(t *testing.T) {
	for _, instructions := range []string{"", "Keep accepted completion authority. No deployment or public release is authorized."} {
		for _, frozenMarked := range []bool{false, true} {
			t.Run(fmt.Sprintf("custom=%t/frozenMarked=%t", instructions != "", frozenMarked), func(t *testing.T) {
				ctx := context.Background()
				s, tokens := outsideSessions(t)
				scope := s.Scopes["c1"]
				scope.Autonomy, scope.Instructions, scope.Limits.Sends = Act, instructions, 2
				s.Scopes["c1"] = scope
				exec(t, s.Core, `INSERT INTO threads(id,scope,key,started_by,state,confined,kind,created_at,updated_at)
					VALUES(2,'c1','worker','owner','running',0,'ordinary',0,0)`)
				sessionOf(t, s.Core, 2, 2)
				exec(t, s.Core, `UPDATE sessions SET state='running' WHERE id=2`)
				wake := "completion-wake"
				if frozenMarked {
					exec(t, s.Core, `UPDATE sessions SET outside_key='completion-wake' WHERE id=1`)
				}
				_, err := s.Confine(ctx, runner.ConfinedLaunch{Session: 1, Thread: 1, Scope: "c1", StateDir: t.TempDir(), Dir: t.TempDir()})
				if err != nil {
					t.Fatal(err)
				}
				if len(tokens.bound) != 1 {
					t.Fatalf("bindings: %d", len(tokens.bound))
				}
				if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
					return store.MarkConversation(ctx, tx, 1, wake, []control.OutsideText{{Kind: "message", ID: "completion-source"}})
				}); err != nil {
					t.Fatal(err)
				}
				// The live session now uses the OTHER logical conversation. The
				// token must still enforce its frozen launch's mark, not this one.
				if frozenMarked {
					exec(t, s.Core, `UPDATE sessions SET outside_key='' WHERE id=1`)
				} else {
					exec(t, s.Core, `UPDATE sessions SET outside_key='completion-wake' WHERE id=1`)
				}
				bound, live := tokens.bound[0], s.APIOf("c1", 1, Act)
				marked, unmarked := live, bound
				if frozenMarked {
					marked, unmarked = bound, live
				}
				// An unmarked authorized send reaches the existing busy refusal;
				// a marked send must stop at proposal creation instead.
				if err := unmarked.Send(ctx, 2, "unmarked", control.Input{Text: "check busy"}, control.Deliver); !errors.Is(err, core.ErrBusy) {
					t.Fatalf("unmarked caller authority changed: %v", err)
				}
				if err := marked.Send(ctx, 2, "marked", control.Input{Text: "approval required"}, control.Refuse); !errors.Is(err, control.ErrProposed) {
					t.Fatalf("marked caller escaped approval: %v", err)
				}
				// With sends=2 the marked conversations share one send. Custom
				// instructions cannot expand it or remove the transaction check.
				if err := marked.Send(ctx, 2, "over", control.Input{Text: "quota"}, control.Refuse); !errors.Is(err, control.ErrForbidden) {
					t.Fatalf("marked quota changed: %v", err)
				}
				for _, api := range []control.API{bound, live} {
					if _, err := api.OperateHost(ctx, "not-a-host-pane"); !errors.Is(err, control.ErrForbidden) {
						t.Fatalf("host tool authority expanded: %v", err)
					}
					if err := api.Trust(ctx, 2, 2, []string{"AGENTS.md"}); !errors.Is(err, control.ErrForbidden) {
						t.Fatalf("trust tool authority expanded: %v", err)
					}
					if err := api.Send(ctx, 1, "confined", control.Input{Text: "no confined writes"}, control.Refuse); !errors.Is(err, control.ErrForbidden) {
						t.Fatalf("confined target allowed: %v", err)
					}
					if _, err := api.Start(ctx, control.StartRequest{Scope: "other", Key: "outside-scope"}); !errors.Is(err, control.ErrForbidden) {
						t.Fatalf("scope authority expanded: %v", err)
					}
				}
				var principal, from, data string
				if err := s.Core.Store.DB.QueryRow(`SELECT principal,from_id FROM proposals`).Scan(&principal, &from); err != nil || principal != "sv" || from != ID("c1") {
					t.Fatalf("caller identity changed: %q %q, %v", principal, from, err)
				}
				if err := s.Core.Store.DB.QueryRow(`SELECT data FROM events WHERE kind='proposal_made'`).Scan(&data); err != nil || !strings.Contains(data, "completion-source") {
					t.Fatalf("proposal provenance lost: %s, %v", data, err)
				}
				var pending, proposals int
				if err := s.Core.Store.DB.QueryRow(`SELECT (SELECT count(*) FROM pending_inputs),(SELECT count(*) FROM proposals)`).Scan(&pending, &proposals); err != nil || pending != 0 || proposals != 1 {
					t.Fatalf("unexpected execution: pending=%d proposals=%d, %v", pending, proposals, err)
				}
			})
		}
	}
}
