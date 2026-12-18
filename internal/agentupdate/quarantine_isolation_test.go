package agentupdate

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

// These tests prove the injected coordinator contract only: a staging-cleanup
// quarantine is per adapter. They use an adapter-keyed storage contract fake,
// not a concrete slot store, installer, scheduler or launch integration.

const (
	quarantined = "quarantined"
	healthy     = "healthy"
)

// Each adapter starts with four distinct selections; every identity in the test
// belongs to exactly one adapter, so borrowing is visible as a foreign ID.
var isolationSelections = map[string]Selections{
	quarantined: {Current: artifact(0x11), Confined: artifact(0x12), LastWorking: artifact(0x13), LastVerified: artifact(0x14)},
	healthy:     {Current: artifact(0x21), Confined: artifact(0x22), LastWorking: artifact(0x23), LastVerified: artifact(0x24)},
}

var (
	quarantinedRelease = Release{ID: artifact(0x15), Version: "private-version", OS: "test", Arch: "test"}
	healthyReleases    = []Release{
		{ID: artifact(0x25), Version: "private-version-1", OS: "test", Arch: "test"},
		{ID: artifact(0x26), Version: "private-version-2", OS: "test", Arch: "test"},
	}
)

// isolationLease pins one artifact for one adapter. released records whether
// anything, including the coordinator, released a pre-existing session lease.
type isolationLease struct {
	adapter  string
	id       ArtifactID
	released bool
}

func (l *isolationLease) ID() ArtifactID { return l.id }
func (l *isolationLease) Release()       { l.released = true }

type isolationSlot struct {
	selections Selections
	stage      ArtifactID // Zero means no private stage is reserved.
	sealed     ArtifactID // A validated, unselected candidate in that stage.
}

type isolationCalls struct {
	discover, install, begin, validate, discard, promote, read, acquire int
}

// isolationStore keeps one slot per adapter, found through key. The shared
// control replaces that lookup with one slot for every adapter.
type isolationStore struct {
	mu         sync.Mutex
	shared     bool
	slots      map[string]*isolationSlot
	calls      map[string]*isolationCalls
	failDelete map[string]bool // Discard fails for these adapters and keeps the stage.
	nextStage  byte
}

func newIsolationStore(shared bool) *isolationStore {
	s := &isolationStore{shared: shared, slots: map[string]*isolationSlot{}, calls: map[string]*isolationCalls{}, failDelete: map[string]bool{}}
	// In the shared control the last write wins, so the healthy adapter would
	// see the quarantined adapter's selections and staging.
	for _, name := range []string{healthy, quarantined} {
		s.calls[name] = &isolationCalls{}
		s.slots[s.key(name)] = &isolationSlot{selections: isolationSelections[name]}
	}
	return s
}

func (s *isolationStore) key(name string) string {
	if s.shared {
		return "shared"
	}
	return name
}

// Caller holds mu.
func (s *isolationStore) slot(name string) *isolationSlot { return s.slots[s.key(name)] }

func (s *isolationStore) count(name string, f func(*isolationCalls)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s.calls[name])
}

func (s *isolationStore) Begin(ctx context.Context, name string, limit int64) (Stage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name].begin++
	if ctx.Err() != nil {
		return Stage{}, privateError
	}
	slot := s.slot(name)
	if slot.stage != (ArtifactID{}) {
		// At most one private stage per adapter, including cleanup leftovers.
		return Stage{}, privateError
	}
	s.nextStage++
	slot.stage = ArtifactID{0xe0, s.nextStage}
	return Stage{Token: slot.stage, Directory: "private-staging/" + name, MaxBytes: limit}, nil
}

func (s *isolationStore) Validate(ctx context.Context, name string, r Release, stage Stage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name].validate++
	slot := s.slot(name)
	if ctx.Err() != nil || slot.stage != stage.Token {
		return privateError
	}
	slot.sealed = r.ID
	return nil
}

func (s *isolationStore) Discard(ctx context.Context, name string, stage Stage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name].discard++
	if s.failDelete[name] {
		return privateError
	}
	if slot := s.slot(name); slot.stage == stage.Token {
		slot.stage, slot.sealed = ArtifactID{}, ArtifactID{}
	}
	return nil
}

func (s *isolationStore) PromoteOrdinary(ctx context.Context, name string, id ArtifactID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name].promote++
	slot := s.slot(name)
	if ctx.Err() != nil || slot.sealed != id {
		return privateError
	}
	slot.selections.Current = id
	return nil
}

func (s *isolationStore) Read(_ context.Context, name string) (Selections, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name].read++
	return s.slot(name).selections, nil
}

func (s *isolationStore) Acquire(_ context.Context, name string, kind SelectionKind) (Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name].acquire++
	id := s.slot(name).selections.Current
	if kind == ConfinedSelection {
		id = s.slot(name).selections.Confined
	}
	if id == (ArtifactID{}) {
		return nil, privateError
	}
	return &isolationLease{adapter: name, id: id}, nil
}

// isolationInstaller hands out its releases in order. Install blocks on the
// barrier for the first call when one is set and fails when fail is set.
type isolationInstaller struct {
	name     string
	store    *isolationStore
	releases []Release
	fail     bool
	entered  chan struct{}
	resume   chan struct{}
}

func (i *isolationInstaller) Discover(context.Context) (Release, error) {
	n := 0
	i.store.count(i.name, func(c *isolationCalls) { c.discover++; n = c.discover })
	if n > len(i.releases) {
		return Release{}, privateError
	}
	return i.releases[n-1], nil
}

func (i *isolationInstaller) Install(ctx context.Context, r Release, s Stage) error {
	n := 0
	i.store.count(i.name, func(c *isolationCalls) { c.install++; n = c.install })
	if n == 1 && i.entered != nil {
		close(i.entered)
		<-i.resume // Deterministic barrier: the test decides when this stage ends.
	}
	if i.fail || ctx.Err() != nil {
		return privateError
	}
	return nil
}

// isolationResult names every check that failed, so the controls can show that
// the same checks fail once isolation or the quarantine is broken.
type isolationResult struct{ failed []string }

func (r *isolationResult) check(ok bool, name string, detail ...any) {
	if !ok {
		r.failed = append(r.failed, name+": "+fmt.Sprint(detail...))
	}
}

func (r *isolationResult) has(name string) bool {
	return slices.ContainsFunc(r.failed, func(f string) bool { return strings.HasPrefix(f, name+":") })
}

type isolationControl int

const (
	isolationContract     isolationControl = iota
	isolationSharedLookup                  // Store lookup ignores the adapter: one shared slot.
	isolationNoQuarantine                  // The coordinator forgets the cleanup quarantine.
)

func kindName(k SelectionKind) string {
	if k == ConfinedSelection {
		return "confined"
	}
	return "ordinary"
}

var allowedBlocked = []Reason{ReasonNone, ReasonCleanup}

// checkStatus reads one adapter's status and checks that it is bounded and
// redacted: typed reasons, bounded attempts and no provider or store text.
func checkStatus(r *isolationResult, c *Coordinator, name, label string) Status {
	s, err := c.Status(context.Background(), name)
	r.check(err == nil, label+"/status-readable", err)
	text := fmt.Sprintf("%v %+v %#v", s, s, s)
	r.check(!strings.Contains(text, "private") && !strings.Contains(text, "secret"), label+"/status-redacted", text)
	r.check(slices.Contains(allowedBlocked, s.Blocked), label+"/status-reason-typed", s.Blocked)
	r.check(s.Attempt >= 0 && s.Attempt <= 3, label+"/status-attempt-bounded", s.Attempt)
	return s
}

func TestQuarantineIsolatedBetweenAdapters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := quarantineIsolationScenario(t, isolationContract)
		for _, f := range r.failed {
			t.Error(f)
		}
	})
}

// The controls run the same scenario with the isolation or the quarantine
// removed and require the named checks to fail behaviorally.
func TestQuarantineIsolationControls(t *testing.T) {
	for _, tc := range []struct {
		name    string
		control isolationControl
		want    []string
	}{
		{"shared-lookup", isolationSharedLookup, []string{
			"healthy/pre-existing-ordinary-lease",
			"healthy/keeps-own-selections-in-flight",
			"quarantined/update-reports-cleanup",
			"healthy/second-update-selections",
			"quarantined/acquires-own-old-ordinary",
			"quarantined/calls",
		}},
		{"no-quarantine", isolationNoQuarantine, []string{
			"quarantined/refused-while-healthy-in-flight",
			"quarantined/no-second-stage-while-healthy-in-flight",
			"quarantined/calls",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := quarantineIsolationScenario(t, tc.control)
				for _, name := range tc.want {
					if !r.has(name) {
						t.Errorf("control did not fail %s; failures: %q", name, r.failed)
					}
				}
			})
		})
	}
}

// quarantineIsolationScenario runs inside a synctest bubble. It calls t only
// for setup errors that make the scenario meaningless; contract checks go to
// the result so that the controls can assert which of them fail.
func quarantineIsolationScenario(t *testing.T, control isolationControl) *isolationResult {
	t.Helper()
	r := &isolationResult{}
	s := newIsolationStore(control == isolationSharedLookup)
	s.failDelete[quarantined] = true
	qi := &isolationInstaller{name: quarantined, store: s, releases: []Release{quarantinedRelease, quarantinedRelease, quarantinedRelease}, fail: true}
	hi := &isolationInstaller{name: healthy, store: s, releases: healthyReleases, entered: make(chan struct{}), resume: make(chan struct{})}
	managed := AdapterPolicy{Installation: Managed, AutoUpdate: true}
	c, err := NewCoordinator(DefaultPolicy(), map[string]Registration{
		quarantined: {managed, qi},
		healthy:     {managed, hi},
	}, s, Options{Attempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// Pre-existing sessions of both adapters, ordinary and confined.
	type held struct {
		lease Lease
		want  ArtifactID
		label string
	}
	var leases []held
	for _, name := range []string{quarantined, healthy} {
		for _, kind := range []SelectionKind{OrdinarySelection, ConfinedSelection} {
			lease, err := c.Acquire(ctx, name, kind)
			want := isolationSelections[name].Current
			if kind == ConfinedSelection {
				want = isolationSelections[name].Confined
			}
			label := fmt.Sprintf("%s/pre-existing-%s-lease", name, kindName(kind))
			r.check(err == nil && lease != nil && lease.ID() == want, label, err)
			if lease != nil {
				leases = append(leases, held{lease, want, label})
			}
		}
	}

	// The healthy adapter holds its own private stage while the other fails.
	healthyDone := make(chan error, 1)
	go func() { healthyDone <- c.Update(ctx, healthy) }()
	<-hi.entered
	synctest.Wait()

	err = c.Update(ctx, quarantined)
	r.check(err == ReasonCleanup, "quarantined/update-reports-cleanup", err)
	if control == isolationNoQuarantine {
		// Negative control: behave as if a failed cleanup did not quarantine.
		c.mu.Lock()
		c.adapters[quarantined].cleanupBlocked = false
		c.mu.Unlock()
	}
	q := checkStatus(r, c, quarantined, "quarantined/after-failure")
	r.check(q.Blocked == ReasonCleanup, "quarantined/status-reports-cleanup", q.Blocked)
	r.check(q.Selections == isolationSelections[quarantined], "quarantined/keeps-own-selections", q.Selections)
	r.check(!q.Active && q.Candidate == (ArtifactID{}) && q.RetryAt.IsZero(), "quarantined/status-idle", q)

	// While the healthy update is still staging, the quarantine refuses
	// another stage for the failed adapter in this coordinator's lifetime.
	err = c.Update(ctx, quarantined)
	r.check(err == ReasonCleanup, "quarantined/refused-while-healthy-in-flight", err)
	s.mu.Lock()
	begins := s.calls[quarantined].begin
	s.mu.Unlock()
	r.check(begins == 1, "quarantined/no-second-stage-while-healthy-in-flight", begins)

	h := checkStatus(r, c, healthy, "healthy/in-flight")
	r.check(h.Active && h.Blocked == ReasonNone && h.Candidate == healthyReleases[0].ID && h.Attempt == 1, "healthy/in-flight-status", h)
	r.check(h.Selections == isolationSelections[healthy], "healthy/keeps-own-selections-in-flight", h.Selections)

	close(hi.resume)
	err = <-healthyDone
	r.check(err == nil, "healthy/first-update-completes", err)
	h = checkStatus(r, c, healthy, "healthy/after-first")
	want := isolationSelections[healthy]
	want.Current = healthyReleases[0].ID
	r.check(h.Selections == want && !h.Active && h.Blocked == ReasonNone, "healthy/first-update-selections", h)
	if lease, err := c.Acquire(ctx, healthy, OrdinarySelection); err != nil || lease.ID() != healthyReleases[0].ID {
		r.check(false, "healthy/acquires-own-new-ordinary", err, lease)
	} else {
		lease.Release()
	}

	// After the quarantine, the healthy adapter keeps updating on its own.
	err = c.Update(ctx, healthy)
	r.check(err == nil, "healthy/second-update-completes", err)
	want.Current = healthyReleases[1].ID
	h = checkStatus(r, c, healthy, "healthy/after-second")
	r.check(h.Selections == want && !h.Active && h.Blocked == ReasonNone, "healthy/second-update-selections", h)
	for _, kind := range []SelectionKind{OrdinarySelection, ConfinedSelection} {
		id := want.Current
		if kind == ConfinedSelection {
			id = want.Confined
		}
		lease, err := c.Acquire(ctx, healthy, kind)
		ok := err == nil && lease != nil && lease.ID() == id && lease.(*isolationLease).adapter == healthy
		r.check(ok, "healthy/acquires-own-"+kindName(kind), err)
		if lease != nil {
			lease.Release()
		}
	}

	// The failed adapter is still quarantined and still launches its old,
	// own selections; it never sees the healthy adapter's new artifact.
	err = c.Update(ctx, quarantined)
	r.check(err == ReasonCleanup, "quarantined/refused-after-healthy-updates", err)
	q = checkStatus(r, c, quarantined, "quarantined/final")
	r.check(q.Selections == isolationSelections[quarantined] && q.Blocked == ReasonCleanup, "quarantined/final-selections", q)
	for _, kind := range []SelectionKind{OrdinarySelection, ConfinedSelection} {
		id := isolationSelections[quarantined].Current
		name := "quarantined/acquires-own-old-ordinary"
		if kind == ConfinedSelection {
			id, name = isolationSelections[quarantined].Confined, "quarantined/acquires-own-old-confined"
		}
		lease, err := c.Acquire(ctx, quarantined, kind)
		r.check(err == nil && lease != nil && lease.ID() == id, name, err)
		if lease != nil {
			lease.Release()
		}
	}

	for _, l := range leases {
		r.check(l.lease.ID() == l.want && !l.lease.(*isolationLease).released, l.label+"-retained", l.lease.ID())
	}

	// Exact per-adapter callbacks. The failed adapter discovered, staged and
	// installed once; cleanup failure ended its attempt without a retry and
	// nothing else reached its storage except reads and acquisitions.
	s.mu.Lock()
	gotQ, gotH := *s.calls[quarantined], *s.calls[healthy]
	s.mu.Unlock()
	wantQ := isolationCalls{discover: 1, install: 1, begin: 1, validate: 0, discard: 1, promote: 0, read: 2, acquire: 4}
	wantH := isolationCalls{discover: 2, install: 2, begin: 2, validate: 2, discard: 2, promote: 2, read: 3, acquire: 5}
	r.check(gotQ == wantQ, "quarantined/calls", fmt.Sprintf("%+v", gotQ))
	r.check(gotH == wantH, "healthy/calls", fmt.Sprintf("%+v", gotH))
	return r
}
