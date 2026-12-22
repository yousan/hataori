package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

// This synthetic seam is deliberately not #1175's table, resolver or binding.
// It checks transactional composition without copying its implementation.
type modelEffortFixture struct {
	c    *Core
	fail bool
}

func (f *modelEffortFixture) Read(ctx context.Context, q store.ModelDefaultReader, scope string) (ModelEffortSnapshot, error) {
	_, configured := f.c.ModelOf(scope, "fixture", "", "")
	out := ModelEffortSnapshot{Agent: "fixture", Configured: configured}
	var revision int
	if err := q.QueryRowContext(ctx, `SELECT value, revision FROM fixture_effort WHERE scope = ?`, scope).Scan(&out.Stored, &revision); err != nil {
		return out, err
	}
	out.Effective = configured
	if out.Stored != "" {
		out.Effective = out.Stored
	}
	out.Version = modelSum([]any{scope, revision, configured})
	return out, nil
}

func (f *modelEffortFixture) Write(ctx context.Context, tx *store.Tx, scope, value, version string) error {
	before, err := f.Read(ctx, tx, scope)
	if err != nil {
		return err
	}
	if version != before.Version {
		return control.ErrModelPreferenceConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE fixture_effort SET value = ?, revision = revision + 1 WHERE scope = ?`, value, scope); err != nil {
		return err
	}
	if f.fail {
		return errors.New("synthetic effort failure after write")
	}
	return nil
}

type modelSelectionFixture struct{}

func (modelSelectionFixture) ValidateSelection(r agent.SelectionRequest) agent.SelectionResult {
	if r.Version != "fixture-v1" || r.Platform != "fixture-platform" {
		return agent.SelectionResult{State: agent.SelectionUnknown, Reason: "unverified fixture version"}
	}
	if r.Mode != agent.SelectionOrdinary || (r.Selection.Model != "model-a" && r.Selection.Model != "model-b") ||
		(r.Selection.Effort != "low" && r.Selection.Effort != "high") || r.Selection.Model == "model-b" && r.Selection.Effort == "high" {
		return agent.SelectionResult{State: agent.SelectionUnsupported, Reason: "unsupported fixture pair"}
	}
	return agent.SelectionResult{State: agent.SelectionSupported, Selection: r.Selection, Revision: "fixture-catalog-v1"}
}

func modelPreferencesFixture(t *testing.T) (*Core, *api, *modelEffortFixture, string) {
	t.Helper()
	c, caller, _ := modelAuthorityFixture()
	c.Model, c.Effort = "model-a", "low"
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	c.Store = s
	t.Cleanup(func() { c.Store.Close() })
	if _, err := s.DB.Exec(`CREATE TABLE fixture_effort (scope TEXT PRIMARY KEY, value TEXT, revision INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO fixture_effort VALUES ('scope', '', 0)`); err != nil {
		t.Fatal(err)
	}
	f := &modelEffortFixture{c: c}
	c.ModelControls = &ModelControlService{Effort: f, Evidence: func(string, string) ModelSelectionEvidence {
		return ModelSelectionEvidence{Validator: modelSelectionFixture{}, Version: "fixture-v1", Platform: "fixture-platform", Revision: "observation-1"}
	}}
	c.ObserveWorkerEffort(context.Background())
	if err := c.InitializeModelDefaults(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, c.As(caller).(*api), f, root
}

func modelView(t *testing.T, a *api) control.ModelPreferenceView {
	t.Helper()
	view, err := a.ModelPreferences(context.Background(), control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: "scope"})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func modelString(s string) *string { return &s }

func TestModelPreferencesAtomicPairAndReadback(t *testing.T) {
	c, a, effort, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	before := modelView(t, a)
	request := control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-b"), Version: before.Version, Key: "model-change"}
	set, err := a.SetModelPreferences(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if set.Model.Stored != "model-b" || set.Model.Configured != "model-a" || set.Model.Requested != "model-b" ||
		set.Model.Source != "stored ordinary override" || set.Effort.Stored != "" || set.ResolvedModel != "model-b" || set.ResolvedEffort != "low" ||
		set.Version == before.Version || set.Applicability != "future ordinary starts only" || !reflect.DeepEqual(set, modelView(t, a)) {
		t.Fatalf("inexact readback: %+v", set)
	}
	// An effort-only change must validate against the current stored model.
	if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: set.Target, Effort: modelString("high"), Version: set.Version, Key: "incompatible"}); !errors.Is(err, control.ErrModelSelectionUnsupported) {
		t.Fatalf("accepted an invalid resolved pair: %v", err)
	}
	if got := modelView(t, a); !reflect.DeepEqual(got, set) {
		t.Fatalf("refused write changed state: %+v", got)
	}
	// Both fields may move together from b/low to a/high without an
	// intermediate invalid combination, and either failure rolls both back.
	pair := control.ModelPreferenceChange{Target: set.Target, Model: modelString("model-a"), Effort: modelString("high"), Version: set.Version, Key: "pair"}
	effort.fail = true
	if _, err := a.SetModelPreferences(ctx, pair); err == nil {
		t.Fatal("synthetic effort failure was ignored")
	}
	effort.fail = false
	if got := modelView(t, a); !reflect.DeepEqual(got, set) {
		t.Fatalf("partial pair committed: %+v", got)
	}
	paired, err := a.SetModelPreferences(ctx, pair)
	if err != nil || paired.ResolvedModel != "model-a" || paired.ResolvedEffort != "high" || paired.Effort.Stored != "high" {
		t.Fatalf("pair write failed: %+v, %v", paired, err)
	}
	// Replays return their committed receipt, even after another update.
	replay, err := a.SetModelPreferences(ctx, request)
	if err != nil || !reflect.DeepEqual(replay, set) {
		t.Fatalf("replay did not return exact original receipt: %+v, %v", replay, err)
	}
	request.Model = modelString("model-a")
	if _, err := a.SetModelPreferences(ctx, request); !errors.Is(err, control.ErrModelPreferenceConflict) {
		t.Fatalf("key reuse changed payload: %v", err)
	}
	cleared, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: paired.Target, Model: modelString(""), Effort: modelString(""), Version: paired.Version, Key: "clear"})
	if err != nil || cleared.Model.Stored != "" || cleared.Effort.Stored != "" || cleared.ResolvedModel != "model-a" || cleared.ResolvedEffort != "low" || cleared.Version == before.Version {
		t.Fatalf("clear did not restore exact fallback with a new version: %+v, %v", cleared, err)
	}
	// The shared configured resolver, also used by supervisors, is unchanged.
	if model, effort := c.ModelOf("scope", "fixture", "", ""); model != "model-a" || effort != "low" {
		t.Fatalf("ordinary preference escaped into shared defaults: %s/%s", model, effort)
	}
	var sessions, threads int
	if err := c.Store.DB.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.DB.QueryRow(`SELECT count(*) FROM threads`).Scan(&threads); err != nil || sessions != 0 || threads != 0 {
		t.Fatalf("preference operation created session state: %d/%d, %v", sessions, threads, err)
	}
}

func TestModelPreferencesConcurrentCASAndRevokedReplay(t *testing.T) {
	c, a, _, _ := modelPreferencesFixture(t)
	before := modelView(t, a)
	requests := []control.ModelPreferenceChange{
		{Target: before.Target, Model: modelString("model-b"), Version: before.Version, Key: "one"},
		{Target: before.Target, Effort: modelString("high"), Version: before.Version, Key: "two"},
	}
	var wg sync.WaitGroup
	errorsOut := make([]error, len(requests))
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errorsOut[i] = a.SetModelPreferences(context.Background(), requests[i])
		}()
	}
	wg.Wait()
	winner := -1
	for i, err := range errorsOut {
		if err == nil {
			if winner != -1 {
				t.Fatal("both concurrent writes succeeded")
			}
			winner = i
		} else if !errors.Is(err, control.ErrModelPreferenceConflict) {
			t.Fatalf("unexpected concurrent result: %v", err)
		}
	}
	if winner == -1 || modelView(t, a).Compatibility != "supported" {
		t.Fatalf("no valid pair committed: %v", errorsOut)
	}
	c.People = people.New([]people.Person{{Name: "new-owner"}, {Name: "owner"}}, "new-owner", map[string][]string{"scope": {"owner"}})
	if got, err := a.SetModelPreferences(context.Background(), requests[winner]); !errors.Is(err, ErrForbidden) || got != (control.ModelPreferenceView{}) {
		t.Fatalf("revoked caller obtained a receipt: %+v, %v", got, err)
	}
}

func TestModelPreferencesStaleVersionCannotOverwrite(t *testing.T) {
	_, a, _, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	before := modelView(t, a)
	set, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-b"), Version: before.Version, Key: "first"})
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{before.Version, ""} {
		_, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-a"), Version: version, Key: "stale-" + version})
		if !errors.Is(err, control.ErrModelPreferenceConflict) && !errors.Is(err, control.ErrModelPreferenceInvalid) {
			t.Fatalf("stale/missing version overwrote a valid pair: %v", err)
		}
		if got := modelView(t, a); !reflect.DeepEqual(got, set) {
			t.Fatalf("stale/missing request changed state: %+v", got)
		}
	}
}

func TestModelPreferencesVersionInvalidationAndRestart(t *testing.T) {
	c, a, _, root := modelPreferencesFixture(t)
	ctx := context.Background()
	before := modelView(t, a)
	set, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-b"), Version: before.Version, Key: "set"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Close(); err != nil {
		t.Fatal(err)
	}
	c.Store, err = store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.InitializeModelDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if got := modelView(t, a); !reflect.DeepEqual(got, set) {
		t.Fatalf("restart changed persisted preference: %+v", got)
	}
	previousEvidence := c.ModelControls.Evidence
	c.ModelControls.Evidence = func(scope, name string) ModelSelectionEvidence {
		e := previousEvidence(scope, name)
		e.Version, e.Revision = "unverified-v2", "observation-2"
		return e
	}
	unknown := modelView(t, a)
	if unknown.Compatibility != "unknown" || unknown.ResolvedModel != "" || unknown.Version == set.Version || unknown.Model.Stored != "model-b" {
		t.Fatalf("unknown capability misrepresented effective state: %+v", unknown)
	}
	for _, version := range []string{set.Version, unknown.Version} {
		if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: set.Target, Model: modelString("model-a"), Version: version, Key: "unknown-" + version}); err == nil {
			t.Fatal("unverified capability admitted a mutation")
		}
	}
	c.ModelControls.Evidence = previousEvidence
	c.Effort = "high"
	if err := c.InitializeModelDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	stale := modelView(t, a)
	if !stale.Model.Stale || stale.Model.Stored != "model-b" || stale.Model.Requested != "model-a" || stale.ResolvedEffort != "high" {
		t.Fatalf("changed baseline did not invalidate overlay: %+v", stale)
	}
	c.Effort = "low"
	if err := c.InitializeModelDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if restored := modelView(t, a); !restored.Model.Stale || restored.Model.Requested != "model-a" || restored.Version == set.Version {
		t.Fatalf("configuration ABA resurrected an override: %+v", restored)
	}
}

func TestModelPreferencesRequireCompleteServiceAndBoundAuthority(t *testing.T) {
	c, a, _, _ := modelPreferencesFixture(t)
	before := modelView(t, a)
	member := a.caller
	member.Principal = "member"
	if _, err := c.As(member).(control.ModelPreferences).SetModelPreferences(context.Background(), control.ModelPreferenceChange{Target: before.Target}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("invalid request bypassed authority: %v", err)
	}
	for _, service := range []*ModelControlService{nil, {}, {Effort: c.ModelControls.Effort}} {
		c.ModelControls = service
		if _, err := a.ModelPreferences(context.Background(), before.Target); !errors.Is(err, control.ErrNotSupported) {
			t.Fatalf("incomplete/uninitialized service exposed data: %v", err)
		}
	}
}

func TestModelConfiguredSourceFollowsSelectedAdapter(t *testing.T) {
	c, _, _ := modelAuthorityFixture()
	c.Model, c.Effort = "legacy", "low"
	c.Agents["second"] = AgentDefaults{Model: "second-model", Effort: "high"}
	c.Scopes["scope"] = Scope{Owner: "chat", Enabled: true, Agent: "second", Model: "scope-model"}
	for _, tc := range []struct {
		agent, model, effort, modelSource, effortSource string
	}{
		{"second", "scope-model", "high", "scope configuration", "adapter configuration"},
		{"fixture", "legacy", "low", "instance configuration", "instance configuration"},
		{"third", "", "", "adapter native default", "adapter native default"},
	} {
		model, effort := c.ModelOf("scope", tc.agent, "", "")
		if model != tc.model || effort != tc.effort || c.modelConfiguredSource("scope", tc.agent, true) != tc.modelSource || c.modelConfiguredSource("scope", tc.agent, false) != tc.effortSource {
			t.Fatalf("wrong selected-adapter precedence for %s: %s/%s", tc.agent, model, effort)
		}
	}
}

// A configuration that returns to an earlier value (A -> B -> A) must not
// accept a version read under the first A, even with no stored model row.
func TestModelPreferencesConfigurationABAWithoutStoredRow(t *testing.T) {
	c, a, _, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	before := modelView(t, a)
	for _, effort := range []string{"high", "low"} {
		c.Effort = effort
		if err := c.InitializeModelDefaults(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-b"), Version: before.Version, Key: "aba"}); !errors.Is(err, control.ErrModelPreferenceConflict) {
		t.Fatalf("a version read before the configuration ABA was accepted: %v", err)
	}
	if got := modelView(t, a); got.Model.Stored != "" || got.Version == before.Version {
		t.Fatalf("configuration ABA kept the old version or wrote: %+v", got)
	}
}

// A scope whose owner client changes and returns must not replay a receipt
// committed under the first binding.
func TestModelPreferencesOwnerReturnDoesNotReplayReceipt(t *testing.T) {
	c, a, _, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	before := modelView(t, a)
	request := control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-b"), Version: before.Version, Key: "owner-return"}
	if _, err := a.SetModelPreferences(ctx, request); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"other-chat", "chat"} {
		sc := c.Scopes["scope"]
		sc.Owner = owner
		c.Scopes["scope"] = sc
		if err := c.InitializeModelDefaults(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := a.SetModelPreferences(ctx, request); !errors.Is(err, control.ErrModelPreferenceConflict) {
		t.Fatalf("an old receipt was replayed after the owner returned: %+v, %v", got, err)
	}
	if got := modelView(t, a); !got.Model.Stale {
		t.Fatalf("the override survived the owner change: %+v", got)
	}
}
