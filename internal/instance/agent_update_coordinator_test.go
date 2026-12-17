package instance

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/agentupdate"
)

func TestParsedAgentUpdateCoordinatorAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, global, adapter string
		admitted              bool
	}{
		{"defaults", "", `{}`, false},
		{"external-opt-in", `{"enabled":true}`, `{"installation":"external","auto_update":true}`, false},
		{"global-disabled", `{"enabled":false}`, `{"installation":"managed","auto_update":true}`, false},
		{"adapter-disabled", `{"enabled":true}`, `{"installation":"managed","auto_update":false}`, false},
		{"managed-defaults", "", `{"installation":"managed"}`, true},
		{"managed-opt-in", `{"enabled":true}`, `{"installation":"managed","auto_update":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, adapters := parseCoordinatorPolicy(t, tc.global, map[string][]byte{"one": []byte(tc.adapter)})
			installer := &policyInstaller{release: policyRelease(2)}
			store := newPolicyStore("one")
			before := store.slots["one"].selections
			c := newParsedCoordinator(t, policy, adapters, store, map[string]*policyInstaller{"one": installer})
			err := c.Update(t.Context(), "one")
			wantCalls := 0
			if tc.admitted {
				wantCalls = 1
				if err != nil {
					t.Fatal(err)
				}
				before.Current = installer.release.ID
			} else if err != agentupdate.ReasonDisabled {
				t.Fatalf("disabled update: %v", err)
			}
			slot := store.slots["one"]
			if installer.discoveries != wantCalls || installer.installs != wantCalls || slot.begins != wantCalls || slot.promotions != wantCalls || slot.discards != wantCalls {
				t.Fatalf("admission calls: discover=%d install=%d begin=%d promote=%d discard=%d; want %d each", installer.discoveries, installer.installs, slot.begins, slot.promotions, slot.discards, wantCalls)
			}
			assertPolicySelections(t, c, "one", before)
		})
	}
}

func TestParsedAgentUpdateCoordinatorDisableDuringStage(t *testing.T) {
	for _, global := range []bool{true, false} {
		for _, reenable := range []bool{false, true} {
			t.Run(fmt.Sprintf("global=%t/reenable=%t", global, reenable), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					const managed = `{"installation":"managed","auto_update":true}`
					policy, adapters := parseCoordinatorPolicy(t, `{"enabled":true}`, map[string][]byte{"one": []byte(managed), "two": []byte(managed)})
					one := &policyInstaller{release: policyRelease(2), entered: make(chan context.Context, 1), resume: make(chan struct{})}
					two := &policyInstaller{release: policyRelease(12), entered: make(chan context.Context, 1), resume: make(chan struct{})}
					unblockOne := sync.OnceFunc(func() { close(one.resume) })
					unblockTwo := sync.OnceFunc(func() { close(two.resume) })
					defer unblockOne()
					defer unblockTwo()
					store := newPolicyStore("one", "two")
					beforeOne, beforeTwo := store.slots["one"].selections, store.slots["two"].selections
					c := newParsedCoordinator(t, policy, adapters, store, map[string]*policyInstaller{"one": one, "two": two})
					ordinary, err := c.Acquire(t.Context(), "one", agentupdate.OrdinarySelection)
					if err != nil {
						t.Fatal(err)
					}
					defer ordinary.Release()
					confined, err := c.Acquire(t.Context(), "one", agentupdate.ConfinedSelection)
					if err != nil {
						t.Fatal(err)
					}
					defer confined.Release()
					oneDone, twoDone := make(chan error, 1), make(chan error, 1)
					go func() { oneDone <- c.Update(t.Context(), "one") }()
					go func() { twoDone <- c.Update(t.Context(), "two") }()
					oneCtx, twoCtx := <-one.entered, <-two.entered

					// Parse a distinct configuration for each setter. The public startup
					// path still refuses managed installations; this is the prepared seam.
					if global {
						disabled, _ := parseCoordinatorPolicy(t, `{"enabled":false}`, map[string][]byte{"one": []byte(managed), "two": []byte(managed)})
						c.SetPolicy(disabled)
					} else {
						_, disabled := parseCoordinatorPolicy(t, `{"enabled":true}`, map[string][]byte{"one": []byte(`{"installation":"managed","auto_update":false}`), "two": []byte(managed)})
						if err := c.SetAdapterPolicy("one", disabled["one"]); err != nil {
							t.Fatal(err)
						}
					}
					if oneCtx.Err() != context.Canceled || (twoCtx.Err() == context.Canceled) != global {
						t.Fatalf("disable cancellation: one=%v two=%v", oneCtx.Err(), twoCtx.Err())
					}
					for _, name := range []string{"one", "two"} {
						if name == "two" && !global {
							continue
						}
						if err := c.Update(t.Context(), name); err != agentupdate.ReasonDisabled {
							t.Fatalf("%s admitted after parsed disable: %v", name, err)
						}
					}
					assertPolicySelections(t, c, "one", beforeOne)
					assertPolicySelections(t, c, "two", beforeTwo)
					if reenable {
						if global {
							c.SetPolicy(policy)
						} else if err := c.SetAdapterPolicy("one", adapters["one"]); err != nil {
							t.Fatal(err)
						}
					}
					unblockTwo()
					wantTwoErr := error(nil)
					if global {
						wantTwoErr = agentupdate.ReasonDisabled
					} else {
						beforeTwo.Current = two.release.ID
					}
					if err := <-twoDone; err != wantTwoErr {
						t.Fatalf("independent adapter: got %v, want %v", err, wantTwoErr)
					}
					unblockOne()
					if err := <-oneDone; err != agentupdate.ReasonDisabled {
						t.Fatalf("stale stage after parsed disable: %v", err)
					}
					assertPolicySelections(t, c, "one", beforeOne)
					assertPolicySelections(t, c, "two", beforeTwo)
					for _, name := range []string{"one", "two"} {
						slot := store.slots[name]
						wantPromotions := 0
						if name == "two" && !global {
							wantPromotions = 1
						}
						if slot.begins != 1 || slot.discards != 1 || slot.promotions != wantPromotions || slot.stage != (agentupdate.Stage{}) {
							t.Fatalf("%s private stage escaped: %+v", name, slot)
						}
					}
					if ordinary.ID() != beforeOne.Current || confined.ID() != beforeOne.Confined || store.slots["one"].held[ordinary.ID()] != 1 || store.slots["one"].held[confined.ID()] != 1 {
						t.Fatal("parsed disable released or changed a running session lease")
					}
					ordinary.Release()
					confined.Release()
					if store.slots["one"].held[ordinary.ID()] != 0 || store.slots["one"].held[confined.ID()] != 0 {
						t.Fatal("explicit release did not unpin the prior selections")
					}
				})
			})
		}
	}
}

func parseCoordinatorPolicy(t *testing.T, global string, sections map[string][]byte) (agentupdate.Policy, map[string]agentupdate.AdapterPolicy) {
	t.Helper()
	p, adapters, err := agentUpdateConfig(json.RawMessage(global), sections)
	if err != nil {
		t.Fatal(err)
	}
	return p, adapters
}

func newParsedCoordinator(t *testing.T, p agentupdate.Policy, adapters map[string]agentupdate.AdapterPolicy, store *policyStore, installers map[string]*policyInstaller) *agentupdate.Coordinator {
	t.Helper()
	registrations := make(map[string]agentupdate.Registration, len(adapters))
	for name, policy := range adapters {
		registrations[name] = agentupdate.Registration{Policy: policy, Installer: installers[name]}
	}
	c, err := agentupdate.NewCoordinator(p, registrations, store, agentupdate.Options{Timeout: time.Minute, CleanupTimeout: time.Second, Attempts: 1, MaxStageBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := c.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return c
}

func assertPolicySelections(t *testing.T, c *agentupdate.Coordinator, name string, want agentupdate.Selections) {
	t.Helper()
	got, err := c.Status(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selections != want {
		t.Fatalf("%s selections: got %+v, want %+v", name, got.Selections, want)
	}
}

func policyRelease(n byte) agentupdate.Release {
	return agentupdate.Release{ID: agentupdate.ArtifactID{n}, Version: "fixture", OS: "test", Arch: "test"}
}

// These normalized contract fakes perform no filesystem or provider I/O and
// confer no launch/receipt integrity. Slots and counters are read only after
// the corresponding synchronous Update or joined update goroutines finish.
type policyInstaller struct {
	release               agentupdate.Release
	discoveries, installs int
	entered               chan context.Context
	resume                chan struct{}
}

func (i *policyInstaller) Discover(ctx context.Context) (agentupdate.Release, error) {
	if err := ctx.Err(); err != nil {
		return agentupdate.Release{}, err
	}
	i.discoveries++
	return i.release, nil
}

func (i *policyInstaller) Install(ctx context.Context, _ agentupdate.Release, _ agentupdate.Stage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	i.installs++
	if i.entered != nil {
		i.entered <- ctx
		// Deliberately finish after cancellation, within a finite fake budget.
		// The coordinator must refuse publication even after re-enabling.
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		select {
		case <-i.resume:
		case <-timer.C:
			return context.DeadlineExceeded
		}
	}
	return nil
}

type policySlot struct {
	selections                   agentupdate.Selections
	stage                        agentupdate.Stage
	validated                    agentupdate.ArtifactID
	held                         map[agentupdate.ArtifactID]int
	begins, promotions, discards int
}

type policyStore struct {
	mu    sync.Mutex
	slots map[string]*policySlot
}

func newPolicyStore(names ...string) *policyStore {
	s := &policyStore{slots: make(map[string]*policySlot, len(names))}
	for n, name := range names {
		id := byte(10*n + 1)
		s.slots[name] = &policySlot{selections: agentupdate.Selections{Current: agentupdate.ArtifactID{id}, Confined: agentupdate.ArtifactID{id + 2}, LastWorking: agentupdate.ArtifactID{id}, LastVerified: agentupdate.ArtifactID{id + 2}}, held: make(map[agentupdate.ArtifactID]int)}
	}
	return s
}

func (s *policyStore) Begin(ctx context.Context, name string, limit int64) (agentupdate.Stage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return agentupdate.Stage{}, err
	}
	slot := s.slots[name]
	if slot.stage != (agentupdate.Stage{}) || limit != 1024 {
		return agentupdate.Stage{}, fmt.Errorf("invalid fixture stage reservation")
	}
	slot.begins++
	slot.stage = agentupdate.Stage{Token: agentupdate.ArtifactID{slot.selections.Current[0] + 100}, Directory: "fixture-stage-" + name, MaxBytes: limit}
	return slot.stage, nil
}

func (s *policyStore) Validate(ctx context.Context, name string, release agentupdate.Release, stage agentupdate.Stage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if stage != s.slots[name].stage || stage == (agentupdate.Stage{}) {
		return fmt.Errorf("unknown fixture stage")
	}
	s.slots[name].validated = release.ID
	return nil
}

func (s *policyStore) PromoteOrdinary(ctx context.Context, name string, id agentupdate.ArtifactID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	slot := s.slots[name]
	if id == (agentupdate.ArtifactID{}) || id != slot.validated {
		return fmt.Errorf("unvalidated fixture candidate")
	}
	slot.promotions++
	slot.selections.Current = id
	return nil
}

func (s *policyStore) Discard(ctx context.Context, name string, stage agentupdate.Stage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	slot := s.slots[name]
	if stage != slot.stage {
		return fmt.Errorf("unknown fixture stage")
	}
	slot.discards++
	slot.stage, slot.validated = agentupdate.Stage{}, agentupdate.ArtifactID{}
	return nil
}

func (s *policyStore) Read(ctx context.Context, name string) (agentupdate.Selections, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots[name].selections, ctx.Err()
}

func (s *policyStore) Acquire(ctx context.Context, name string, kind agentupdate.SelectionKind) (agentupdate.Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slot := s.slots[name]
	id := slot.selections.Current
	if kind == agentupdate.ConfinedSelection {
		id = slot.selections.Confined
	}
	slot.held[id]++
	return &policyLease{id: id, release: sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		slot.held[id]--
	})}, nil
}

type policyLease struct {
	id      agentupdate.ArtifactID
	release func()
}

func (l *policyLease) ID() agentupdate.ArtifactID { return l.id }
func (l *policyLease) Release()                   { l.release() }
