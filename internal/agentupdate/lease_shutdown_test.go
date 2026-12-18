package agentupdate

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

// These tests prove the coordinator's lease lifetime contract through disable
// and Close against a recording Store double. The double tracks one pin per
// Acquire; it is not evidence of real immutable launch objects or receipts.

// leaseLifetimeAssertion names the lifetime check below. The negative controls
// look for it, so a control fails this assertion rather than an unrelated one.
const leaseLifetimeAssertion = "lease lifetime"

// recordedPin is one independent pin. Two leases of the same object hold two
// pins; releasing one leaves the other held.
type recordedPin struct {
	serial   int
	adapter  string
	kind     SelectionKind
	object   ArtifactID
	releases int
}

type recordedLease struct {
	store *recordingStore
	pin   *recordedPin
}

// ID reports the object pinned at Acquire, never the current selection.
func (l *recordedLease) ID() ArtifactID { return l.pin.object }
func (l *recordedLease) Release() {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	l.pin.releases++
}

type recordingStore struct {
	mu         sync.Mutex
	selections map[string]Selections
	pins       []*recordedPin
	refused    []SelectionKind
	staged     []Stage
	discarded  []Stage
	promotions int
	// promote is a barrier run before the commit, outside mu.
	promote func()
	// releaseOnDiscard is a negative control: a store whose staging cleanup
	// releases every issued pin, which the contract forbids.
	releaseOnDiscard bool
}

func newRecordingStore() *recordingStore {
	return &recordingStore{selections: map[string]Selections{
		"one": {Current: artifact(1), Confined: artifact(3), LastWorking: artifact(1), LastVerified: artifact(3)},
		// No confined selection: a confined request must refuse, not fall back.
		"two": {Current: artifact(5), LastWorking: artifact(5)},
	}}
}

func (s *recordingStore) Begin(ctx context.Context, name string, limit int64) (Stage, error) {
	if err := ctx.Err(); err != nil {
		return Stage{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stage := Stage{Token: ArtifactID{0x90, byte(len(s.staged) + 1)}, Directory: "private-staging", MaxBytes: limit}
	s.staged = append(s.staged, stage)
	return stage, nil
}

func (s *recordingStore) Validate(ctx context.Context, _ string, _ Release, _ Stage) error {
	return ctx.Err()
}

func (s *recordingStore) Discard(_ context.Context, _ string, stage Stage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discarded = append(s.discarded, stage)
	if s.releaseOnDiscard {
		for _, p := range s.pins {
			p.releases++
		}
	}
	return nil
}

func (s *recordingStore) PromoteOrdinary(ctx context.Context, name string, id ArtifactID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.promote != nil {
		s.promote()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sel := s.selections[name]
	sel.Current = id
	s.selections[name] = sel
	s.promotions++
	return nil
}

func (s *recordingStore) Read(ctx context.Context, name string) (Selections, error) {
	if err := ctx.Err(); err != nil {
		return Selections{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selections[name], nil
}

func (s *recordingStore) Acquire(ctx context.Context, name string, kind SelectionKind) (Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.selections[name].Current
	if kind == ConfinedSelection {
		id = s.selections[name].Confined
	}
	if id == (ArtifactID{}) {
		s.refused = append(s.refused, kind)
		return nil, privateError
	}
	p := &recordedPin{serial: len(s.pins) + 1, adapter: name, kind: kind, object: id}
	s.pins = append(s.pins, p)
	return &recordedLease{store: s, pin: p}, nil
}

func (s *recordingStore) pinCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pins)
}

// holders records how often each holder released its own lease. Only the test,
// acting as each session, calls Release through it.
type holders struct {
	leases   []*recordedLease
	released map[*recordedPin]int
}

func (h *holders) acquire(t *testing.T, c *Coordinator, name string, kind SelectionKind, want ArtifactID) *recordedLease {
	t.Helper()
	lease, err := c.Acquire(t.Context(), name, kind)
	if err != nil {
		t.Fatal("acquire", name, kind, err)
	}
	l := lease.(*recordedLease)
	if l.ID() != want || l.pin.kind != kind || l.pin.adapter != name {
		t.Fatalf("acquired pin %+v, want %s kind %d object %v", *l.pin, name, kind, want)
	}
	h.leases = append(h.leases, l)
	return l
}

func (h *holders) release(l *recordedLease) {
	h.released[l.pin]++
	l.Release()
}

// checkLeaseLifetime is the named lifetime assertion: every pin the store
// issued has been released exactly as often as its holder released it, so a
// pin is held until its holder's Release and released once by it. Disable,
// Close and staging cleanup must not change any pin.
func checkLeaseLifetime(s *recordingStore, h *holders, point string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var violations []string
	if len(s.pins) != len(h.leases) {
		violations = append(violations, fmt.Sprintf("%s at %s: store issued %d pins to %d holders", leaseLifetimeAssertion, point, len(s.pins), len(h.leases)))
	}
	for _, p := range s.pins {
		if want := h.released[p]; p.releases != want {
			violations = append(violations, fmt.Sprintf("%s at %s: pin %d (%s kind %d) released %d times, its holder released it %d times", leaseLifetimeAssertion, point, p.serial, p.adapter, p.kind, p.releases, want))
		}
	}
	return violations
}

type leaseShutdownCase struct {
	// promoted: a promotion commits before disable takes effect. Otherwise the
	// staged attempt is canceled during install, before promotion.
	promoted bool
	// global disables through SetPolicy, otherwise through SetAdapterPolicy.
	global bool
}

func (tc leaseShutdownCase) String() string {
	phase, scope := "canceled-before-promotion", "adapter"
	if tc.promoted {
		phase = "promoted-before-disable"
	}
	if tc.global {
		scope = "global"
	}
	return phase + "/" + scope
}

var leaseShutdownCases = []leaseShutdownCase{{true, true}, {true, false}, {false, true}, {false, false}}

type leaseShutdownControl int

const (
	noControl leaseShutdownControl = iota
	releaseOnDiscardControl
	releaseOnCloseControl
)

func (c leaseShutdownControl) String() string {
	return [...]string{"none", "release-on-discard", "release-on-close"}[c]
}

// runLeaseShutdown acquires leases, disables updates during a staged attempt,
// closes the coordinator, then lets each holder release. Contract failures
// other than lease lifetime fail t; lifetime violations are returned, so the
// negative controls can show that they fail exactly that assertion.
func runLeaseShutdown(t *testing.T, tc leaseShutdownCase, control leaseShutdownControl) []string {
	var violations []string
	// The bubble's fake clock and durable-block detection make every barrier
	// deterministic; synctest.Test also fails if any goroutine is left blocked.
	synctest.Test(t, func(t *testing.T) {
		s := newRecordingStore()
		s.releaseOnDiscard = control == releaseOnDiscardControl
		entered, resume := make(chan struct{}), make(chan struct{})
		var installCtx context.Context
		i := fakeInstaller{}
		if tc.promoted {
			s.promote = func() { close(entered); <-resume }
		} else {
			// Deliberately ignores cancellation: the stage stays private until it
			// returns, after disable and Close.
			i.install = func(ctx context.Context, _ Release, _ Stage) error {
				installCtx = ctx
				close(entered)
				<-resume
				return nil
			}
		}
		managed := AdapterPolicy{Installation: Managed, AutoUpdate: true}
		c, err := NewCoordinator(DefaultPolicy(), map[string]Registration{
			"one": {managed, i},
			"two": {managed, fakeInstaller{}},
		}, s, Options{})
		if err != nil {
			t.Fatal(err)
		}
		h := &holders{released: map[*recordedPin]int{}}
		check := func(point string) { violations = append(violations, checkLeaseLifetime(s, h, point)...) }

		first := h.acquire(t, c, "one", OrdinarySelection, artifact(1))
		second := h.acquire(t, c, "one", OrdinarySelection, artifact(1))
		confined := h.acquire(t, c, "one", ConfinedSelection, artifact(3))
		other := h.acquire(t, c, "two", OrdinarySelection, artifact(5))
		// A missing confined selection refuses without pinning the ordinary one.
		if lease, err := c.Acquire(t.Context(), "two", ConfinedSelection); err != ReasonSelection || lease != nil {
			t.Fatal("missing confined selection did not refuse", lease, err)
		}
		if len(s.refused) != 1 || s.refused[0] != ConfinedSelection || s.pinCount() != len(h.leases) {
			t.Fatal("confined refusal fell back to another pin", s.refused, s.pinCount())
		}

		updateDone := make(chan error, 1)
		go func() { updateDone <- c.Update(t.Context(), "one") }()
		<-entered
		disabled := make(chan error, 1)
		go func() {
			if tc.global {
				p := DefaultPolicy()
				p.Enabled = false
				c.SetPolicy(p)
				disabled <- nil
				return
			}
			disabled <- c.SetAdapterPolicy("one", AdapterPolicy{Installation: Managed})
		}()
		if tc.promoted {
			// The disable waits for the publication that already started.
			synctest.Wait()
			select {
			case <-disabled:
				t.Fatal("disable returned while a publication could still commit")
			default:
			}
			close(resume)
		}
		if err := <-disabled; err != nil {
			t.Fatal(err)
		}
		check("disable")

		shutdown := func(ctx context.Context) error {
			err := c.Close(ctx)
			if control == releaseOnCloseControl {
				for _, l := range h.leases {
					l.Release()
				}
			}
			return err
		}
		var late *recordedLease
		if tc.promoted {
			if err := <-updateDone; err != nil && err != ReasonDisabled {
				t.Fatal("promoted update", err)
			}
			// Disable does not affect acquisition: a new session gets the
			// committed promotion and holds its own pin through Close.
			late = h.acquire(t, c, "one", OrdinarySelection, artifact(2))
			if err := shutdown(t.Context()); err != nil {
				t.Fatal("Close after a finished update", err)
			}
		} else {
			if installCtx.Err() == nil {
				t.Fatal("disable did not cancel the staged attempt")
			}
			late = h.acquire(t, c, "one", OrdinarySelection, artifact(1))
			// The install ignores cancellation, so Close cancels but cannot join yet.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := shutdown(ctx); err != ReasonCanceled {
				t.Fatal("Close with a staged attempt still running", err)
			}
			check("close before join")
			close(resume)
			if err := <-updateDone; err != ReasonStopped {
				t.Fatal("staged update after Close", err)
			}
			if err := c.Close(t.Context()); err != nil {
				t.Fatal("follow-up Close did not join", err)
			}
		}
		if len(s.staged) != 1 || len(s.discarded) != 1 || s.discarded[0] != s.staged[0] {
			t.Fatal("staged attempt not discarded exactly once", s.staged, s.discarded)
		}
		check("close and stage discard")

		if lease, err := c.Acquire(t.Context(), "one", OrdinarySelection); err != ReasonStopped || lease != nil || s.pinCount() != len(h.leases) {
			t.Fatal("acquired after Close", lease, err)
		}
		// Retained references follow the existing contract: an ordinary
		// promotion changes Current only; a canceled attempt changes nothing.
		want := Selections{Current: artifact(1), Confined: artifact(3), LastWorking: artifact(1), LastVerified: artifact(3)}
		promotions := 0
		if tc.promoted {
			want.Current = artifact(2)
			promotions = 1
		}
		for name, want := range map[string]Selections{"one": want, "two": {Current: artifact(5), LastWorking: artifact(5)}} {
			got, err := c.Status(t.Context(), name)
			if err != nil || got.Selections != want || got.Blocked != ReasonStopped {
				t.Fatalf("%s after Close: %+v, %v; want %+v", name, got, err, want)
			}
		}
		if s.promotions != promotions {
			t.Fatal("promotions", s.promotions, "want", promotions)
		}
		// Sessions keep the exact objects they acquired.
		for l, id := range map[*recordedLease]ArtifactID{first: artifact(1), second: artifact(1), confined: artifact(3), other: artifact(5), late: late.pin.object} {
			if l.ID() != id {
				t.Fatal("lease changed object", l.pin.serial, l.ID(), id)
			}
		}

		// Each holder releases its own pin; the others stay held.
		for n, l := range []*recordedLease{second, confined, late, first, other} {
			h.release(l)
			check(fmt.Sprintf("holder release %d", n+1))
		}
		if control == noControl {
			s.mu.Lock()
			for _, p := range s.pins {
				if p.releases != 1 {
					t.Errorf("pin %d released %d times", p.serial, p.releases)
				}
			}
			s.mu.Unlock()
		}
	})
	return violations
}

func TestLeaseShutdownRetainsIssuedLeasesThroughDisableAndClose(t *testing.T) {
	for _, tc := range leaseShutdownCases {
		t.Run(tc.String(), func(t *testing.T) {
			if v := runLeaseShutdown(t, tc, noControl); len(v) != 0 {
				t.Fatal(strings.Join(v, "\n"))
			}
		})
	}
}

// The controls compile against the same Store and Lease contracts and release
// issued leases during stage discard or Close; each must fail the named
// lifetime assertion, proving that assertion detects early release.
func TestLeaseShutdownControlsFailLifetimeAssertion(t *testing.T) {
	for _, control := range []leaseShutdownControl{releaseOnDiscardControl, releaseOnCloseControl} {
		for _, tc := range leaseShutdownCases {
			t.Run(control.String()+"/"+tc.String(), func(t *testing.T) {
				v := runLeaseShutdown(t, tc, control)
				if len(v) == 0 || !strings.HasPrefix(v[0], leaseLifetimeAssertion+" at ") {
					t.Fatal("control did not fail the lease lifetime assertion", v)
				}
			})
		}
	}
}
