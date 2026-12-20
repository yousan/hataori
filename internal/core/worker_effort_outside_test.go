package core

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

type effortOutsideHook struct {
	once    sync.Once
	atStart func()
}

func (h *effortOutsideHook) Run(_ context.Context, call control.HookCall) control.HookResult {
	h.once.Do(h.atStart)
	return control.HookResult{Text: call.Text}
}

// Both proposal routes freeze the exact pre-hook effort. A late mark must not
// cause the transaction fallback to reread a concurrently changed preference.
func TestWorkerEffortOutsideProposalsKeepResolvedValue(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("late-mark=%t", late), func(t *testing.T) {
			f, _, asksIn, _ := proposalFixture(t)
			saved := saveEffort(t, f.core)
			api := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpStart | control.OpRead, AsksIn: asksIn, ProposeOutside: true})
			hooks := 0
			if late {
				f.core.Hooks = &effortOutsideHook{atStart: func() {
					hooks++
					markOutside(t, f.core, asksIn, "")
					if _, err := effortOwner(f.core, "owner").SetWorkerEffort(t.Context(), "s", saved.Version, "low"); err != nil {
						t.Fatal(err)
					}
				}}
			} else {
				markOutside(t, f.core, asksIn, "")
			}
			before := f.runner.Calls()
			_, err := api.Start(t.Context(), control.StartRequest{Key: "effort-outside", Scope: "s", Repo: "repo", Input: control.Input{Text: "synthetic marked effort"}})
			proposalOf(t, err)
			if f.runner.Calls() != before {
				t.Fatal("marked start reached worker before approval")
			}
			if late && hooks != 1 {
				t.Fatal("late-mark transaction boundary not exercised", hooks)
			}
			d, err := f.owner.Thread(t.Context(), asksIn, 0, 0)
			if err != nil || len(d.Requests) != 1 {
				t.Fatal("missing exact proposal", d, err)
			}
			f.core.Hooks = nil
			// Both configuration and preference may change before approval; it must
			// still launch the recorded value from before the mark/transaction race.
			sc := f.core.Scopes["s"]
			sc.Effort = "max"
			f.core.Scopes["s"] = sc
			if err := f.owner.Answer(t.Context(), d.Requests[0].ID, control.Answer{Allow: true}); err != nil {
				t.Fatal(err)
			}
			var effort string
			if err := f.core.Store.DB.QueryRow(`SELECT effort FROM sessions ORDER BY id DESC LIMIT 1`).Scan(&effort); err != nil || effort != "high" {
				t.Fatal("proposal lost its once-resolved effort", effort, err)
			}
		})
	}
}

func TestWorkerEffortOutsideAcceptedKeyDoesNotReadPreference(t *testing.T) {
	f, _, asksIn, _ := proposalFixture(t)
	saveEffort(t, f.core)
	api := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpStart | control.OpRead, AsksIn: asksIn, ProposeOutside: true})
	r := control.StartRequest{Key: "effort-accepted-mark", Scope: "s", Thread: "effort-accepted-mark", Input: control.Input{Text: "synthetic accepted effort"}}
	id, err := api.Start(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	calls := f.runner.Calls()
	proposals := count(t, f.core.Store, "proposals")
	markOutside(t, f.core, asksIn, "")
	if _, err := f.core.Store.DB.Exec(`DROP TABLE dashboard_worker_effort_sources`); err != nil {
		t.Fatal(err)
	}
	again, err := api.Start(t.Context(), r)
	if err != nil || again != id || f.runner.Calls() != calls || count(t, f.core.Store, "proposals") != proposals {
		t.Fatal("accepted replay observed preference or became proposal", again, err)
	}
}
