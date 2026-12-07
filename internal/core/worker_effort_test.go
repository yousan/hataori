package core

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func TestWorkerEffortPreferenceAndActualLaunchDefaults(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	ctx := context.Background()
	sc := f.core.Scopes["s"]
	sc.Effort = "medium"
	f.core.Scopes["s"] = sc
	f.core.Agents = map[string]AgentDefaults{"fake": {}, "other": {Effort: "low"}}
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}
	a := f.core.As(caller).(control.WorkerEffortPreferences)
	start := func(key, agent, effort string) control.ThreadID {
		t.Helper()
		id, err := f.owner.Start(ctx, control.StartRequest{Key: key, Scope: "s", Thread: key, Agent: agent, Effort: effort})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	effortOf := func(id control.ThreadID) string {
		t.Helper()
		var effort string
		if err := f.core.Store.DB.QueryRow(`SELECT effort FROM sessions WHERE thread_id=? ORDER BY id DESC LIMIT 1`, id).Scan(&effort); err != nil {
			t.Fatal(err)
		}
		return effort
	}
	before := start("before", "", "")
	if effortOf(before) != "medium" {
		t.Fatal("configured effort was not used")
	}
	initial, err := a.WorkerEffort(ctx, "s")
	if err != nil || initial.Effective != "medium" || initial.Effort != "" || initial.Version == "" {
		t.Fatalf("initial %+v %v", initial, err)
	}
	if _, err := a.SetWorkerEffort(ctx, "s", initial.Version, "unsupported"); !errors.Is(err, control.ErrPreferenceInvalid) {
		t.Fatal("invalid effort accepted", err)
	}
	for _, v := range []string{"", "stale"} {
		if _, err := a.SetWorkerEffort(ctx, "s", v, "high"); !errors.Is(err, control.ErrPreferenceConflict) {
			t.Fatal("stale preference accepted", err)
		}
	}
	saved, err := a.SetWorkerEffort(ctx, "s", initial.Version, "high")
	if err != nil || saved.Effort != "high" || saved.Effective != "high" || saved.Version == initial.Version {
		t.Fatalf("saved %+v %v", saved, err)
	}
	read, err := a.WorkerEffort(ctx, "s")
	if err != nil || read != saved {
		t.Fatal("read-back differs", err)
	}
	if effortOf(before) != "medium" || len(f.runner.calls) != 1 || !reflect.DeepEqual(sc, f.core.Scopes["s"]) {
		t.Fatal("preference changed an existing session, policy or worker")
	}
	if effortOf(start("after", "", "")) != "high" {
		t.Fatal("future ordinary launch ignored preference")
	}
	if effortOf(start("explicit", "", "low")) != "low" {
		t.Fatal("preference replaced explicit effort")
	}
	if effortOf(start("other-agent", "other", "")) != "low" {
		t.Fatal("preference crossed agent boundary")
	}
	_, supervisorEffort := f.core.ModelOf("s", "fake", "", "")
	if supervisorEffort != "medium" {
		t.Fatal("supervisor ModelOf changed")
	}
	f.core.Workspaces = confinedWorkspaces{}
	id, err := f.core.StartConfined(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}, control.StartRequest{Key: "confined", Scope: "s", Thread: "confined"}, control.KindConversation, InDir(t.TempDir()))
	if err != nil || effortOf(id) != "medium" {
		t.Fatal("confined launch used ordinary override", err)
	}
	for _, mutate := range []func(*control.Caller){
		func(c *control.Caller) { c.Principal = "other" }, func(c *control.Caller) { c.Principal = "" }, func(c *control.Caller) { c.Scopes = []string{"off"} },
		func(c *control.Caller) { c.May = 0 }, func(c *control.Caller) { c.From = "chat:agent" }, func(c *control.Caller) { c.Via = "plugin" },
		func(c *control.Caller) { c.Propose = true }, func(c *control.Caller) { c.NoText = true }, func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Scopes"}} },
	} {
		c := caller
		mutate(&c)
		denied := f.core.As(c).(control.WorkerEffortPreferences)
		if _, err := denied.WorkerEffort(ctx, "s"); !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("read accepted %+v %v", c, err)
		}
		if _, err := denied.SetWorkerEffort(ctx, "s", saved.Version, "low"); !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("write accepted %+v %v", c, err)
		}
	}
	readonly := caller
	readonly.May = control.OpRead
	if _, err := f.core.As(readonly).(control.WorkerEffortPreferences).SetWorkerEffort(ctx, "s", saved.Version, "low"); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("read-only wrote preference", err)
	}
	same, err := a.SetWorkerEffort(ctx, "s", saved.Version, "high")
	if err != nil || same.Version == saved.Version {
		t.Fatal("same save reused version", err)
	}
	if _, err := a.SetWorkerEffort(ctx, "s", saved.Version, "low"); !errors.Is(err, control.ErrPreferenceConflict) {
		t.Fatal("old writer replaced effort", err)
	}
	cleared, err := a.SetWorkerEffort(ctx, "s", same.Version, "")
	if err != nil || cleared.Effective != "medium" || cleared.Effort != "" || cleared.Version == initial.Version {
		t.Fatal("clear failed", err)
	}
	kept, err := a.SetWorkerEffort(ctx, "s", cleared.Version, "high")
	if err != nil {
		t.Fatal(err)
	}
	sc.Effort = "low"
	f.core.Scopes["s"] = sc
	changed, err := a.WorkerEffort(ctx, "s")
	if err != nil || changed.Effective != "low" || changed.Effort != "" || changed.Version == kept.Version {
		t.Fatal("source change retained override", err)
	}
	if _, err := a.SetWorkerEffort(ctx, "s", kept.Version, "max"); !errors.Is(err, control.ErrPreferenceConflict) {
		t.Fatal("old binding accepted", err)
	}
	f.core.People = people.New(nil, "new-owner", nil)
	if _, err := a.WorkerEffort(ctx, "s"); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("old owner retained read", err)
	}
}

func TestWorkerEffortKeepsEmptyAndSelectedProposalValues(t *testing.T) {
	for _, initially := range []string{"", "low"} {
		t.Run(initially, func(t *testing.T) {
			ctx := context.Background()
			f, proposer, asksIn, _ := proposalFixture(t)
			sc := f.core.Scopes["s"]
			sc.Effort = ""
			f.core.Scopes["s"] = sc
			a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}).(control.WorkerEffortPreferences)
			current, err := a.WorkerEffort(ctx, "s")
			if err != nil {
				t.Fatal(err)
			}
			if initially != "" {
				current, err = a.SetWorkerEffort(ctx, "s", current.Version, initially)
				if err != nil {
					t.Fatal(err)
				}
			}
			_, err = proposer.Start(ctx, control.StartRequest{Key: "frozen-effort", Scope: "s", Repo: "repo", Input: control.Input{Text: "Synthetic proposal"}})
			proposalOf(t, err)
			d, err := f.owner.Thread(ctx, asksIn, 0, 0)
			if err != nil || len(d.Requests) != 1 {
				t.Fatal("missing proposal", err)
			}
			if _, err := a.SetWorkerEffort(ctx, "s", current.Version, "high"); err != nil {
				t.Fatal(err)
			}
			// Approval keeps the recorded effort even if configuration also drifts.
			sc.Effort = "max"
			f.core.Scopes["s"] = sc
			if err := f.owner.Answer(ctx, d.Requests[0].ID, control.Answer{Allow: true}); err != nil {
				t.Fatal(err)
			}
			var effort string
			if err := f.core.Store.DB.QueryRow(`SELECT effort FROM sessions ORDER BY id DESC LIMIT 1`).Scan(&effort); err != nil || effort != initially {
				t.Fatalf("approved effort %q, wanted frozen %q: %v", effort, initially, err)
			}
		})
	}
}

func TestWorkerEffortAcceptedKeySurvivesPreferenceChangesAndFailure(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	ctx := context.Background()
	r := control.StartRequest{Key: "accepted", Scope: "s", Thread: "accepted"}
	id, err := f.owner.Start(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}).(control.WorkerEffortPreferences)
	current, err := a.WorkerEffort(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetWorkerEffort(ctx, "s", current.Version, "high"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`DROP TABLE dashboard_worker_effort`); err != nil {
		t.Fatal(err)
	}
	again, err := f.owner.Start(ctx, r)
	if err != nil || again != id || len(f.runner.calls) != 1 {
		t.Fatalf("accepted-key replay changed: %d %v %v", again, err, f.runner.calls)
	}
}

type preferenceResumeRunner struct {
	*fakeRunner
	st     *store.Store
	effort string
}

func (r *preferenceResumeRunner) Resume(ctx context.Context, sid int64, in FirstInput) error {
	// The runner's launch source is the recorded session, not current defaults.
	if err := r.st.DB.QueryRowContext(ctx, `SELECT effort FROM sessions WHERE id=?`, sid).Scan(&r.effort); err != nil {
		return err
	}
	return r.fakeRunner.Resume(ctx, sid, in)
}

func TestWorkerEffortPreferenceKeepsResumedSessionSelection(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	ctx := context.Background()
	runner := &preferenceResumeRunner{fakeRunner: f.runner, st: f.core.Store}
	f.core.Runner = runner
	id, err := f.owner.Start(ctx, control.StartRequest{Key: "resume-selection", Scope: "s", Thread: "resume-selection"})
	if err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.core.current(ctx, f.core.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady})
	if err := f.core.Machine.Apply(ctx, sid, session.Input{Kind: session.IdleTimeout}); err != nil {
		t.Fatal(err)
	}
	a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}).(control.WorkerEffortPreferences)
	current, err := a.WorkerEffort(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetWorkerEffort(ctx, "s", current.Version, "high"); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.Send(ctx, id, "resume-input", control.Input{Text: "Synthetic resume"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if runner.effort != "e-default" {
		t.Fatalf("resume selected %q, expected recorded e-default", runner.effort)
	}
}
