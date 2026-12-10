package agentupdate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var privateError = errors.New("https://private.invalid/token=secret provider output")

func artifact(n byte) ArtifactID { return ArtifactID{n} }

type fakeInstaller struct {
	discover func(context.Context) (Release, error)
	install  func(context.Context, Release, Stage) error
}

func (f fakeInstaller) Discover(ctx context.Context) (Release, error) {
	if f.discover != nil {
		return f.discover(ctx)
	}
	return Release{ID: artifact(2), Version: "private-version", OS: "test", Arch: "test"}, nil
}

func (f fakeInstaller) Install(ctx context.Context, r Release, s Stage) error {
	if f.install != nil {
		return f.install(ctx, r, s)
	}
	return nil
}

type fakeLease struct{ id ArtifactID }

func (l *fakeLease) ID() ArtifactID { return l.id }
func (l *fakeLease) Release()       {}

// This is a storage contract fake, not evidence of filesystem/receipt integrity.
// Those implementations and their platform tests belong to the next child.
type fakeStore struct {
	mu                           sync.Mutex
	selections                   Selections
	begin                        func(context.Context, string, int64) (Stage, error)
	validate                     func(context.Context, string, Release, Stage) error
	discard                      func(context.Context, string, Stage) error
	promote                      func(context.Context, string, ArtifactID) error
	acquire                      func(context.Context, string, SelectionKind) (Lease, error)
	stages, promotions, discards int
}

func (s *fakeStore) Begin(ctx context.Context, name string, limit int64) (Stage, error) {
	s.mu.Lock()
	s.stages++
	s.mu.Unlock()
	if s.begin != nil {
		return s.begin(ctx, name, limit)
	}
	return Stage{Token: artifact(9), Directory: "private-staging", MaxBytes: limit}, nil
}
func (s *fakeStore) Validate(ctx context.Context, name string, r Release, stage Stage) error {
	if s.validate != nil {
		return s.validate(ctx, name, r, stage)
	}
	return nil
}
func (s *fakeStore) Discard(ctx context.Context, name string, stage Stage) error {
	s.mu.Lock()
	s.discards++
	s.mu.Unlock()
	if s.discard != nil {
		return s.discard(ctx, name, stage)
	}
	return nil
}
func (s *fakeStore) PromoteOrdinary(ctx context.Context, name string, id ArtifactID) error {
	if s.promote != nil {
		if err := s.promote(ctx, name, id); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promotions++
	s.selections.Current = id
	return nil
}
func (s *fakeStore) Read(context.Context, string) (Selections, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selections, nil
}
func (s *fakeStore) Acquire(ctx context.Context, name string, kind SelectionKind) (Lease, error) {
	if s.acquire != nil {
		return s.acquire(ctx, name, kind)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.selections.Current
	if kind == ConfinedSelection {
		id = s.selections.Confined
	}
	if id == (ArtifactID{}) {
		return nil, privateError
	}
	return &fakeLease{id}, nil
}

func initialStore() *fakeStore {
	return &fakeStore{selections: Selections{Current: artifact(1), Confined: artifact(3), LastWorking: artifact(1), LastVerified: artifact(3)}}
}
func coordinator(t *testing.T, s *fakeStore, i Installer, o Options) *Coordinator {
	t.Helper()
	c, err := NewCoordinator(DefaultPolicy(), map[string]Registration{
		"one": {AdapterPolicy{Installation: Managed, AutoUpdate: true}, i},
		"two": {AdapterPolicy{Installation: Managed, AutoUpdate: true}, fakeInstaller{}},
	}, s, o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func status(t *testing.T, c *Coordinator, name string) Status {
	t.Helper()
	s, err := c.Status(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCoordinatorIndependentSelectionsAndSessionContinuity(t *testing.T) {
	s := initialStore()
	c := coordinator(t, s, fakeInstaller{}, Options{})
	ordinary, err := c.Acquire(t.Context(), "one", OrdinarySelection)
	if err != nil {
		t.Fatal(err)
	}
	defer ordinary.Release()
	confined, err := c.Acquire(t.Context(), "one", ConfinedSelection)
	if err != nil {
		t.Fatal(err)
	}
	defer confined.Release()
	if err := c.Update(t.Context(), "one"); err != nil {
		t.Fatal(err)
	}
	got := status(t, c, "one")
	if got.Current != artifact(2) || got.Confined != artifact(3) || got.LastVerified != artifact(3) || got.LastWorking != artifact(1) {
		t.Fatalf("selection independence: %+v", got)
	}
	if ordinary.ID() != artifact(1) || confined.ID() != artifact(3) {
		t.Fatal("existing session changed artifact")
	}
	next, err := c.Acquire(t.Context(), "one", OrdinarySelection)
	if err != nil || next.ID() != artifact(2) {
		t.Fatal("new session did not acquire promoted slot", err)
	}
	next.Release()
	s.mu.Lock()
	s.selections.Confined = ArtifactID{}
	s.mu.Unlock()
	if _, err := c.Acquire(t.Context(), "one", ConfinedSelection); err != ReasonSelection {
		t.Fatal("missing confined slot did not refuse", err)
	}
	ordinaryOnly, err := c.Acquire(t.Context(), "one", OrdinarySelection)
	if err != nil || ordinaryOnly.ID() != artifact(2) {
		t.Fatal("missing confined receipt blocked ordinary use", err)
	}
	ordinaryOnly.Release()
	if got.Candidate != (ArtifactID{}) || got.Active || got.Blocked != ReasonNone || s.discards != 1 {
		t.Fatalf("unfinished state: %+v", got)
	}
}

func TestCoordinatorFailureKeepsBothSelectionsAndHidesErrors(t *testing.T) {
	for _, phase := range []Reason{ReasonDiscovery, ReasonStaging, ReasonInstall, ReasonValidation, ReasonPromotion} {
		t.Run(string(phase), func(t *testing.T) {
			s := initialStore()
			before := s.selections
			i := fakeInstaller{}
			switch phase {
			case ReasonDiscovery:
				i.discover = func(context.Context) (Release, error) { return Release{}, privateError }
			case ReasonStaging:
				s.begin = func(context.Context, string, int64) (Stage, error) { return Stage{}, privateError }
			case ReasonInstall:
				i.install = func(context.Context, Release, Stage) error { return privateError }
			case ReasonValidation:
				s.validate = func(context.Context, string, Release, Stage) error { return privateError }
			case ReasonPromotion:
				s.promote = func(context.Context, string, ArtifactID) error { return privateError }
			}
			c := coordinator(t, s, i, Options{Attempts: 1})
			if err := c.Update(t.Context(), "one"); err != phase {
				t.Fatal(err)
			}
			got := status(t, c, "one")
			if got.Selections != before || got.Blocked != phase {
				t.Fatalf("failed update changed selections/status: %+v", got)
			}
			if strings.Contains(fmt.Sprint(got), "private") || strings.Contains(fmt.Sprint(got), "secret") {
				t.Fatal("status leaked provider data")
			}
			for _, kind := range []SelectionKind{OrdinarySelection, ConfinedSelection} {
				lease, err := c.Acquire(t.Context(), "one", kind)
				if err != nil {
					t.Fatal("previous selection unusable", err)
				}
				lease.Release()
			}
		})
	}
}

func TestCoordinatorFakeClockCappedRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []time.Time
		i := fakeInstaller{discover: func(context.Context) (Release, error) {
			calls = append(calls, time.Now())
			return Release{}, privateError
		}}
		c := coordinator(t, initialStore(), i, Options{Attempts: 5, Backoff: time.Second, MaxBackoff: 2 * time.Second})
		started := time.Now()
		if err := c.Update(t.Context(), "one"); err != ReasonDiscovery {
			t.Fatal(err)
		}
		want := []time.Duration{0, time.Second, 3 * time.Second, 5 * time.Second, 7 * time.Second}
		if len(calls) != len(want) {
			t.Fatal("unbounded or missing retries", calls)
		}
		for n, call := range calls {
			if call.Sub(started) != want[n] {
				t.Fatal("backoff", calls)
			}
		}
	})
}

func TestCoordinatorFakeClockTimeoutIncludesBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := coordinator(t, initialStore(), fakeInstaller{discover: func(context.Context) (Release, error) { calls++; return Release{}, privateError }}, Options{Timeout: 2500 * time.Millisecond, Attempts: 5})
		start := time.Now()
		if err := c.Update(t.Context(), "one"); err != ReasonTimeout {
			t.Fatal(err)
		}
		if time.Since(start) != 2500*time.Millisecond || calls != 2 {
			t.Fatal("attempt exceeded total deadline", calls, time.Since(start))
		}
	})
}

func TestCoordinatorFakeClockCancelsInFlightAndBoundsCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := initialStore()
		c := coordinator(t, s, fakeInstaller{install: func(ctx context.Context, _ Release, _ Stage) error { <-ctx.Done(); return privateError }}, Options{Timeout: 3 * time.Second})
		start := time.Now()
		if err := c.Update(t.Context(), "one"); err != ReasonTimeout {
			t.Fatal(err)
		}
		if time.Since(start) != 3*time.Second || s.promotions != 0 || s.discards != 1 {
			t.Fatal("in-flight timeout failed")
		}
		s.discard = func(ctx context.Context, _ string, _ Stage) error { <-ctx.Done(); return privateError }
		c = coordinator(t, s, fakeInstaller{}, Options{CleanupTimeout: 2 * time.Second})
		start = time.Now()
		if err := c.Update(t.Context(), "one"); err != ReasonCleanup || time.Since(start) != 2*time.Second {
			t.Fatal("unbounded cleanup", err)
		}
		stages := s.stages
		if err := c.Update(t.Context(), "one"); err != ReasonCleanup || s.stages != stages {
			t.Fatal("cleanup failure permits staging buildup", err)
		}
	})
}

func TestCoordinatorDisableInvalidatesEveryPhaseAndReenable(t *testing.T) {
	for _, global := range []bool{true, false} {
		for _, phase := range []string{"discovery", "stage", "install", "validation", "retry"} {
			t.Run(fmt.Sprint(global, "/", phase), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := initialStore()
					before := s.selections
					entered, resume := make(chan struct{}), make(chan struct{})
					var canceled context.Context
					block := func(ctx context.Context) { canceled = ctx; close(entered); <-resume } // Deliberately ignores cancellation.
					i := fakeInstaller{}
					switch phase {
					case "discovery":
						i.discover = func(ctx context.Context) (Release, error) { block(ctx); return fakeInstaller{}.Discover(ctx) }
					case "stage":
						s.begin = func(ctx context.Context, name string, limit int64) (Stage, error) {
							if name == "one" {
								block(ctx)
							}
							return Stage{artifact(9), "private", limit}, nil
						}
					case "install":
						i.install = func(ctx context.Context, _ Release, _ Stage) error { block(ctx); return nil }
					case "validation":
						s.validate = func(ctx context.Context, name string, _ Release, _ Stage) error {
							if name == "one" {
								block(ctx)
							}
							return nil
						}
					case "retry":
						i.discover = func(ctx context.Context) (Release, error) {
							canceled = ctx
							close(entered)
							return Release{}, privateError
						}
					}
					c := coordinator(t, s, i, Options{})
					done := make(chan error, 1)
					go func() { done <- c.Update(t.Context(), "one") }()
					<-entered
					synctest.Wait()
					if err := c.Update(t.Context(), "one"); err != ReasonBusy {
						t.Fatal("concurrent update admitted", err)
					}
					if phase == "retry" && status(t, c, "one").RetryAt.IsZero() {
						t.Fatal("missing typed retry status")
					}
					if global {
						p := DefaultPolicy()
						p.Enabled = false
						c.SetPolicy(p)
					} else {
						if err := c.SetAdapterPolicy("one", AdapterPolicy{Installation: Managed}); err != nil {
							t.Fatal(err)
						}
					}
					if canceled.Err() == nil {
						t.Fatal("disable did not cancel in-flight context")
					}
					got := status(t, c, "one")
					if got.Blocked != ReasonDisabled || got.Candidate != (ArtifactID{}) || !got.RetryAt.IsZero() {
						t.Fatalf("stale queued/staged status: %+v", got)
					}
					if err := c.Update(t.Context(), "one"); err != ReasonDisabled {
						t.Fatal("disabled update admitted", err)
					}
					if !global {
						if err := c.Update(t.Context(), "two"); err != nil {
							t.Fatal("adapter disable affected other adapter", err)
						}
						s.mu.Lock()
						s.selections = before
						s.promotions = 0
						s.mu.Unlock()
					}
					// Re-enabling cannot resurrect an already invalidated stage.
					if global {
						c.SetPolicy(DefaultPolicy())
					} else {
						_ = c.SetAdapterPolicy("one", AdapterPolicy{Managed, true})
					}
					close(resume)
					if err := <-done; err != ReasonDisabled {
						t.Fatal("old generation resumed", err)
					}
					if s.selections != before || s.promotions != 0 {
						t.Fatal("stale promotion after disable/re-enable")
					}
					if phase == "discovery" || phase == "retry" {
						if s.stages != 0 && global {
							t.Fatal("disabled discovery created stage")
						}
					}
				})
			})
		}
	}
}

func TestCoordinatorSerializesLaunchPromotionAndOffSwitch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := initialStore()
		entered, resume := make(chan struct{}), make(chan struct{})
		s.promote = func(context.Context, string, ArtifactID) error { close(entered); <-resume; return nil }
		c := coordinator(t, s, fakeInstaller{}, Options{})
		updateDone := make(chan error, 1)
		go func() { updateDone <- c.Update(t.Context(), "one") }()
		<-entered
		disabled, acquired := make(chan struct{}), make(chan Lease, 1)
		go func() { p := DefaultPolicy(); p.Enabled = false; c.SetPolicy(p); close(disabled) }()
		go func() {
			lease, err := c.Acquire(t.Context(), "one", OrdinarySelection)
			if err != nil {
				t.Error(err)
			}
			acquired <- lease
		}()
		synctest.Wait()
		disableEarly, acquireEarly := false, false
		select {
		case <-disabled:
			disableEarly = true
		default:
		}
		select {
		case lease := <-acquired:
			acquireEarly = true
			acquired <- lease
		default:
		}
		close(resume)
		<-disabled
		lease := <-acquired
		if lease == nil || lease.ID() != artifact(2) {
			t.Fatal("launch did not acquire committed object")
		}
		lease.Release()
		// Promotion linearized before disable; its committed selection is kept.
		if err := <-updateDone; err != nil && err != ReasonDisabled {
			t.Fatal(err)
		}
		if got := status(t, c, "one"); got.Current != artifact(2) || got.Blocked != ReasonDisabled {
			t.Fatal(got)
		}
		if disableEarly {
			t.Fatal("disable returned while publication could still commit")
		}
		if acquireEarly {
			t.Fatal("launch bypassed publication lock")
		}
	})
}

func TestCoordinatorSerializesPromotionAndAdapterOffSwitch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := initialStore()
		entered, resume := make(chan struct{}), make(chan struct{})
		s.promote = func(context.Context, string, ArtifactID) error { close(entered); <-resume; return nil }
		c := coordinator(t, s, fakeInstaller{}, Options{})
		updateDone := make(chan error, 1)
		go func() { updateDone <- c.Update(t.Context(), "one") }()
		<-entered
		disabled := make(chan error, 1)
		go func() { disabled <- c.SetAdapterPolicy("one", AdapterPolicy{Installation: Managed}) }()
		synctest.Wait()
		disableEarly := false
		select {
		case err := <-disabled:
			disableEarly = true
			disabled <- err
		default:
		}
		close(resume)
		if err := <-disabled; err != nil {
			t.Fatal(err)
		}
		// Promotion linearized before disable; its committed selection is kept.
		if err := <-updateDone; err != nil && err != ReasonDisabled {
			t.Fatal(err)
		}
		if got := status(t, c, "one"); got.Current != artifact(2) || got.Blocked != ReasonDisabled {
			t.Fatal(got)
		}
		if disableEarly {
			t.Fatal("SetAdapterPolicy returned while a publication could still commit")
		}
	})
}

func TestCoordinatorRefusesExternalAndInvalidBounds(t *testing.T) {
	called := false
	i := fakeInstaller{discover: func(context.Context) (Release, error) { called = true; return Release{}, privateError }}
	c := coordinator(t, initialStore(), i, Options{})
	for _, p := range []AdapterPolicy{DefaultAdapterPolicy(), {Installation: Managed}, {Installation: "unknown", AutoUpdate: true}} {
		if err := c.SetAdapterPolicy("one", p); err != nil {
			t.Fatal(err)
		}
		if err := c.Update(t.Context(), "one"); err != ReasonDisabled {
			t.Fatal(err)
		}
	}
	if called {
		t.Fatal("external or disabled installation adopted")
	}
	for _, o := range []Options{
		{Timeout: 31 * time.Minute}, {CleanupTimeout: 2 * time.Minute}, {Attempts: 6},
		{Backoff: -1}, {MaxBackoff: 2 * time.Minute}, {MaxStageBytes: 5 << 30},
	} {
		if _, err := NewCoordinator(DefaultPolicy(), nil, initialStore(), o); err != ReasonInvalid {
			t.Fatal("unbounded options accepted", o, err)
		}
	}
}

func TestCoordinatorSelectionWaitHonorsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := initialStore()
		entered, resume := make(chan struct{}), make(chan struct{})
		s.promote = func(context.Context, string, ArtifactID) error { close(entered); <-resume; return nil }
		c := coordinator(t, s, fakeInstaller{}, Options{Timeout: 2 * time.Second})
		done := make(chan error, 1)
		go func() { done <- c.Update(t.Context(), "one") }()
		<-entered
		start := time.Now()
		_, err := c.Acquire(t.Context(), "one", OrdinarySelection)
		if err != ReasonSelection || time.Since(start) != 2*time.Second {
			t.Fatal("selection lock wait was unbounded", err)
		}
		close(resume)
		<-done
	})
}

func TestCoordinatorUpdateDeadlineIndependentOfOtherAdapterSelection(t *testing.T) {
	for _, phase := range []string{"install", "publication"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := initialStore()
				installEntered, installed := make(chan struct{}), make(chan struct{})
				acquireEntered, releaseAcquire := make(chan struct{}), make(chan struct{})
				s.acquire = func(context.Context, string, SelectionKind) (Lease, error) {
					close(acquireEntered)
					<-releaseAcquire
					return &fakeLease{artifact(1)}, nil
				}
				i := fakeInstaller{install: func(ctx context.Context, _ Release, _ Stage) error {
					close(installEntered)
					if phase == "install" {
						<-ctx.Done()
						return privateError
					}
					<-installed
					return nil
				}}
				c := coordinator(t, s, i, Options{Timeout: 10 * time.Second})
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				updateDone, acquireDone := make(chan error, 1), make(chan error, 1)
				go func() { updateDone <- c.Update(ctx, "one") }()
				<-installEntered
				go func() {
					lease, err := c.Acquire(t.Context(), "two", OrdinarySelection)
					if lease != nil {
						lease.Release()
					}
					acquireDone <- err
				}()
				<-acquireEntered
				close(installed)
				time.Sleep(2 * time.Second)
				var result error
				returned := false
				select {
				case result = <-updateDone:
					returned = true
				default:
				}
				close(releaseAcquire)
				if !returned {
					result = <-updateDone
				}
				if err := <-acquireDone; err != nil {
					t.Fatal(err)
				}
				if !returned || result != ReasonTimeout {
					t.Fatal("short update waited for unrelated selection beyond deadline", returned, result)
				}
				if s.promotions != 0 || s.discards != 1 {
					t.Fatal("expired attempt published or lost its cleanup")
				}
			})
		})
	}
}

func TestCoordinatorCloseCancelsAndJoinsPrivateStage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, resume := make(chan struct{}), make(chan struct{})
		s := initialStore()
		c := coordinator(t, s, fakeInstaller{install: func(context.Context, Release, Stage) error { close(entered); <-resume; return nil }}, Options{})
		done := make(chan error, 1)
		go func() { done <- c.Update(t.Context(), "one") }()
		<-entered
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := c.Close(ctx); err != ReasonCanceled {
			t.Fatal("unjoined work reported as stopped", err)
		}
		if err := c.Update(t.Context(), "two"); err != ReasonStopped {
			t.Fatal(err)
		}
		close(resume)
		if err := <-done; err != ReasonStopped {
			t.Fatal(err)
		}
		if err := c.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s.promotions != 0 || s.discards != 1 {
			t.Fatal("shutdown stage escaped")
		}
	})
}

// The caller's context bounds only Close's join: cancellation and the stop of
// admission happen even when ctx is done on entry or expires while another
// operation holds the publication lock.
func TestCoordinatorCloseCancelsBeforeHonoringCallerContext(t *testing.T) {
	for _, variant := range []string{"canceled", "deadline-during-acquire"} {
		t.Run(variant, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := initialStore()
				entered, resume := make(chan struct{}), make(chan struct{})
				releaseInstall := sync.OnceFunc(func() { close(resume) })
				defer releaseInstall() // Lets a failed run end without a bubble deadlock.
				var installCtx context.Context
				// Deliberately ignores cancellation.
				i := fakeInstaller{install: func(ctx context.Context, _ Release, _ Stage) error {
					installCtx = ctx
					close(entered)
					<-resume
					return nil
				}}
				c := coordinator(t, s, i, Options{})
				updateDone := make(chan error, 1)
				go func() { updateDone <- c.Update(t.Context(), "one") }()
				<-entered

				acquireDone := make(chan error, 1)
				releaseAcquire := make(chan struct{})
				unblockAcquire := sync.OnceFunc(func() { close(releaseAcquire) })
				defer unblockAcquire()
				ctx, cancel := context.WithCancel(t.Context())
				wantWait := time.Duration(0)
				if variant == "canceled" {
					cancel()
				} else {
					acquireEntered := make(chan struct{})
					s.acquire = func(context.Context, string, SelectionKind) (Lease, error) {
						close(acquireEntered)
						<-releaseAcquire
						return &fakeLease{artifact(1)}, nil
					}
					go func() {
						lease, err := c.Acquire(t.Context(), "two", OrdinarySelection)
						if lease != nil {
							lease.Release()
						}
						acquireDone <- err
					}()
					<-acquireEntered
					ctx, cancel = context.WithTimeout(t.Context(), 5*time.Second)
					wantWait = 5 * time.Second
				}
				defer cancel()

				start := time.Now()
				if err := c.Close(ctx); err != ReasonCanceled {
					t.Fatal("unjoined work not reported as canceled", err)
				}
				if waited := time.Since(start); waited != wantWait {
					t.Fatal("Close waited", waited)
				}
				if installCtx.Err() == nil {
					t.Fatal("Close did not cancel the in-flight update")
				}
				for _, name := range []string{"one", "two"} {
					if err := c.Update(t.Context(), name); err != ReasonStopped {
						t.Fatal("update admitted after Close", name, err)
					}
				}
				releaseInstall()
				if err := <-updateDone; err != ReasonStopped {
					t.Fatal("in-flight update", err)
				}
				unblockAcquire()
				if variant != "canceled" {
					if err := <-acquireDone; err != nil {
						t.Fatal(err)
					}
				}
				if err := c.Close(t.Context()); err != nil {
					t.Fatal("follow-up Close did not report a full join", err)
				}
				if s.promotions != 0 || s.discards != 1 || s.selections.Current != artifact(1) {
					t.Fatal("update promoted after Close", s.promotions, s.discards)
				}
			})
		})
	}
}

func TestCoordinatorCloseWithDoneContextAndNoWorkIsFullJoin(t *testing.T) {
	c := coordinator(t, initialStore(), fakeInstaller{}, Options{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Close(ctx); err != nil {
		t.Fatal("nothing to join, but Close reported", err)
	}
	if err := c.Update(t.Context(), "one"); err != ReasonStopped {
		t.Fatal(err)
	}
}
