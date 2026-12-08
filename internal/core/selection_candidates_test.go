package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// Synthetic samples only: nothing here probes a CLI, worker, host or provider.

var selectionNow = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

func selectionSample() SelectionSample {
	return SelectionSample{Agent: "fixture", CLIVersion: "fixture-v1", Platform: "fixture-platform",
		LaunchPolicy: "policy-1", ExpiresAt: selectionNow.Add(time.Minute)}
}

func selectionCore() *Core {
	c, _, _ := modelAuthorityFixture()
	c.Machine = &session.Machine{Now: func() time.Time { return selectionNow }}
	return c
}

func TestSelectionCandidatesRefuseUnknownCoverage(t *testing.T) {
	observed := func() *SelectionObservations {
		o := NewSelectionObservations()
		if err := o.Record(selectionSample()); err != nil {
			t.Fatal(err)
		}
		return o
	}
	for _, tc := range []struct {
		name   string
		obs    func() *SelectionObservations
		edit   func(*Core)
		scope  string
		agent  string
		now    time.Time
		target []string
	}{
		{"no sample", NewSelectionObservations, nil, "scope", "fixture", selectionNow, []string{"local"}},
		{"nil observations", func() *SelectionObservations { return nil }, nil, "scope", "fixture", selectionNow, []string{"local"}},
		{"expired", observed, nil, "scope", "fixture", selectionNow.Add(time.Minute), []string{"local"}},
		{"other agent", observed, nil, "scope", "other", selectionNow, []string{"local"}},
		{"forgotten", func() *SelectionObservations { o := observed(); o.Forget("fixture"); return o }, nil, "scope", "fixture", selectionNow, []string{"local"}},
		{"unknown scope", observed, nil, "missing", "fixture", selectionNow, nil},
		{"scope excludes local", observed, func(c *Core) {
			sc := c.Scopes["scope"]
			sc.Machines = []string{}
			c.Scopes["scope"] = sc
		}, "scope", "fixture", selectionNow, nil},
		{"local excludes agent", observed, func(c *Core) { c.LocalAgents = []string{"other"} }, "scope", "fixture", selectionNow, nil},
		{"remote also eligible", observed, func(c *Core) {
			c.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}, "remote": {}}}
		}, "scope", "fixture", selectionNow, []string{"local", "remote"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := selectionCore()
			if tc.edit != nil {
				tc.edit(c)
			}
			s := c.ReadSelectionCandidates(tc.obs(), tc.scope, tc.agent, tc.now)
			if s.Complete || s.Reason == "" || s.Revision == "" {
				t.Fatalf("incomplete coverage read as complete: %+v", s)
			}
			var got []string
			for _, x := range s.Candidates {
				got = append(got, x.Target)
			}
			if len(got) != len(tc.target) || len(got) > 0 && got[len(got)-1] != tc.target[len(tc.target)-1] {
				t.Fatalf("eligible targets %v, want %v", got, tc.target)
			}
			if e := SelectionEvidence(s, modelSelectionFixture{}); e != (ModelSelectionEvidence{}) {
				t.Fatalf("incomplete snapshot produced evidence: %+v", e)
			}
		})
	}
}

func TestSelectionCandidatesLocalOnlyCoverage(t *testing.T) {
	for name, edit := range map[string]func(*Core){
		"implicit local": nil,
		"scope limited to local": func(c *Core) {
			c.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}, "remote": {}}}
			sc := c.Scopes["scope"]
			sc.Machines = []string{"local"}
			c.Scopes["scope"] = sc
		},
		"remote excludes agent": func(c *Core) {
			c.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {}, "remote": {Agents: []string{"other"}}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := selectionCore()
			if edit != nil {
				edit(c)
			}
			o := NewSelectionObservations()
			if err := o.Record(selectionSample()); err != nil {
				t.Fatal(err)
			}
			s := c.ReadSelectionCandidates(o, "scope", "fixture", selectionNow)
			if !s.Complete || len(s.Candidates) != 1 || s.Candidates[0].Target != "local" {
				t.Fatalf("complete local coverage not recognised: %+v", s)
			}
			if again := c.ReadSelectionCandidates(o, "scope", "fixture", selectionNow.Add(time.Second)); again.Revision != s.Revision {
				t.Fatal("an unchanged observation changed revision between reads")
			}
			e := SelectionEvidence(s, modelSelectionFixture{})
			if e.Version != "fixture-v1" || e.Platform != "fixture-platform" || e.Revision != s.Revision {
				t.Fatalf("evidence does not carry the observation: %+v", e)
			}
			if SelectionEvidence(s, nil) != (ModelSelectionEvidence{}) {
				t.Fatal("evidence without an adapter validator")
			}
		})
	}
}

func TestSelectionSampleRefusesMissingFields(t *testing.T) {
	for name, edit := range map[string]func(*SelectionSample){
		"agent":    func(s *SelectionSample) { s.Agent = "" },
		"version":  func(s *SelectionSample) { s.CLIVersion = "" },
		"platform": func(s *SelectionSample) { s.Platform = "" },
		"policy":   func(s *SelectionSample) { s.LaunchPolicy = "" },
		"expiry":   func(s *SelectionSample) { s.ExpiresAt = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			s := selectionSample()
			edit(&s)
			o := NewSelectionObservations()
			if err := o.Record(s); err == nil {
				t.Fatal("incomplete sample accepted")
			}
			if snap := selectionCore().ReadSelectionCandidates(o, "scope", "fixture", selectionNow); snap.Complete {
				t.Fatal("refused sample became evidence")
			}
		})
	}
}

// A return to earlier observed values (A -> B -> A) must not restore a
// revision a client may still hold.
func TestSelectionCandidatesRevisionIsNeverReused(t *testing.T) {
	c := selectionCore()
	o := NewSelectionObservations()
	seen := map[string]bool{}
	a, b := selectionSample(), selectionSample()
	b.CLIVersion = "fixture-v2"
	for i, s := range []SelectionSample{a, b, a, a} {
		if err := o.Record(s); err != nil {
			t.Fatal(err)
		}
		rev := c.ReadSelectionCandidates(o, "scope", "fixture", selectionNow).Revision
		if seen[rev] {
			t.Fatalf("record %d reused revision %s", i, rev)
		}
		seen[rev] = true
	}
	other := NewSelectionObservations()
	if err := other.Record(a); err != nil {
		t.Fatal(err)
	}
	if seen[c.ReadSelectionCandidates(other, "scope", "fixture", selectionNow).Revision] {
		t.Fatal("a new process epoch reused an earlier revision")
	}
}

// The producer drives the existing model controls: unknown refuses, a current
// observation is supported, and a re-observation invalidates held versions.
func TestSelectionCandidatesFeedModelControls(t *testing.T) {
	c, a, _, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	c.Machine = &session.Machine{Now: func() time.Time { return selectionNow }}
	o := NewSelectionObservations()
	c.ModelControls.Evidence = c.LocalSelectionEvidence(o, map[string]agent.SelectionValidator{"fixture": modelSelectionFixture{}})

	unknown := modelView(t, a)
	if unknown.Compatibility != "unknown" {
		t.Fatalf("no observation read as %q", unknown.Compatibility)
	}
	if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: unknown.Target,
		Model: modelString("model-b"), Version: unknown.Version, Key: "unobserved"}); !errors.Is(err, control.ErrModelSelectionUnknown) {
		t.Fatalf("write without observation: %v", err)
	}

	if err := o.Record(selectionSample()); err != nil {
		t.Fatal(err)
	}
	held := modelView(t, a)
	if held.Compatibility != "supported" {
		t.Fatalf("observed local target read as %q: %s", held.Compatibility, held.Reason)
	}
	if err := o.Record(selectionSample()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: held.Target,
		Model: modelString("model-b"), Version: held.Version, Key: "stale"}); !errors.Is(err, control.ErrModelPreferenceConflict) {
		t.Fatalf("version from before a re-observation accepted: %v", err)
	}
	fresh := modelView(t, a)
	if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: fresh.Target,
		Model: modelString("model-b"), Version: fresh.Version, Key: "fresh"}); err != nil {
		t.Fatal(err)
	}

	c.Machine.Now = func() time.Time { return selectionNow.Add(time.Minute) }
	if v := modelView(t, a); v.Compatibility != "unknown" {
		t.Fatalf("expired observation read as %q", v.Compatibility)
	}
}
