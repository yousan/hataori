package supervisor

import (
	"testing"
	"time"
)

// Only Now is used: advancing this fake Clock never sleeps or starts a timer.
type capacityClock struct{ now time.Time }

func (c *capacityClock) Now() time.Time { return c.now }
func (c *capacityClock) After(time.Duration) <-chan time.Time {
	panic("capacity policy must not schedule work")
}

var _ Clock = (*capacityClock)(nil)

func capacityFixture() (*capacityClock, capacityObservation) {
	c := &capacityClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	return c, capacityObservation{Now: c.Now(), Quiet: 30 * time.Second, Target: 3, Running: 1}
}

func capacityCheck(t *testing.T, state capacityState, observed capacityObservation, want bool) capacityState {
	t.Helper()
	next, candidate := reduceCapacity(state, observed)
	if candidate != want {
		t.Fatalf("at %s: candidate = %v, want %v; state = %+v", observed.Now, candidate, want, next)
	}
	return next
}

func TestCapacityQuietBoundaryAndRetry(t *testing.T) {
	c, observed := capacityFixture()
	state := capacityCheck(t, capacityState{}, observed, false)
	c.now = c.now.Add(observed.Quiet - time.Nanosecond)
	observed.Now = c.Now()
	state = capacityCheck(t, state, observed, false)
	c.now = c.now.Add(time.Nanosecond)
	observed.Now = c.Now()
	state = capacityCheck(t, state, observed, true)
	// Candidate creation, a held budget and an undelivered send all leave the
	// delivery observation empty. Re-evaluation must not consume eligibility.
	for range 3 {
		next := capacityCheck(t, state, observed, true)
		if next != state || !next.LastAccepted.IsZero() {
			t.Fatalf("undelivered candidate mutated state: %+v -> %+v", state, next)
		}
	}
	observed.Now = observed.Now.Add(2 * time.Hour)
	capacityCheck(t, state, observed, true)
}

func TestCapacityAcceptedDeliveryHour(t *testing.T) {
	_, observed := capacityFixture()
	state := capacityCheck(t, capacityState{}, observed, false)
	observed.Now = observed.Now.Add(observed.Quiet)
	state = capacityCheck(t, state, observed, true)
	observed.AcceptedDelivery = observed.Now
	state = capacityCheck(t, state, observed, false)
	if state.LastAccepted != observed.Now {
		t.Fatal("accepted delivery was not recorded")
	}
	observed.Now = observed.Now.Add(time.Hour - time.Nanosecond)
	state = capacityCheck(t, state, observed, false)
	observed.Now = observed.Now.Add(time.Nanosecond)
	state = capacityCheck(t, state, observed, true)
	// Replaying the same accepted delivery does not open another hour.
	if next := capacityCheck(t, state, observed, true); next != state {
		t.Fatal("repeated delivery changed state")
	}
	observed.AcceptedDelivery = observed.Now
	capacityCheck(t, state, observed, false)
}

func TestCapacityWakeRestartsQuiet(t *testing.T) {
	_, observed := capacityFixture()
	state := capacityCheck(t, capacityState{}, observed, false)
	observed.Now = observed.Now.Add(20 * time.Second)
	observed.Wake = observed.Now
	state = capacityCheck(t, state, observed, false)
	observed.Now = observed.Wake.Add(observed.Quiet - time.Nanosecond)
	state = capacityCheck(t, state, observed, false)
	observed.Now = observed.Now.Add(time.Nanosecond)
	state = capacityCheck(t, state, observed, true)
	// Omitted and older observations cannot undo the already observed wake.
	observed.Wake = time.Time{}
	if next := capacityCheck(t, state, observed, true); next != state {
		t.Fatal("omitting an observed wake changed state")
	}
}

func TestCapacityHumanAndWorkerResetHour(t *testing.T) {
	for _, kind := range []string{"human", "worker"} {
		t.Run(kind, func(t *testing.T) {
			_, observed := capacityFixture()
			state := capacityCheck(t, capacityState{}, observed, false)
			observed.Now = observed.Now.Add(observed.Quiet)
			observed.AcceptedDelivery = observed.Now
			state = capacityCheck(t, state, observed, false)
			observed.Now = observed.Now.Add(observed.Quiet / 2)
			if kind == "human" {
				observed.HumanInput = observed.Now
			} else {
				observed.WorkerStart = observed.Now
			}
			// Resetting the hour cannot bypass quiet after the accepted wake.
			state = capacityCheck(t, state, observed, false)
			observed.Now = observed.Now.Add(observed.Quiet/2 - time.Nanosecond)
			state = capacityCheck(t, state, observed, false)
			observed.Now = observed.Now.Add(time.Nanosecond)
			state = capacityCheck(t, state, observed, true)
			state = capacityCheck(t, state, observed, true)
			// A later acceptance starts a new hour; replay of the reset must
			// not clear that new hour.
			observed.AcceptedDelivery = observed.Now
			state = capacityCheck(t, state, observed, false)
			observed.Now = observed.Now.Add(observed.Quiet)
			state = capacityCheck(t, state, observed, false)
			observed.AcceptedDelivery = observed.AcceptedDelivery.Add(-time.Second)
			capacityCheck(t, state, observed, false)
		})
	}
}

func TestCapacityDisabledAndRecoveredDeficit(t *testing.T) {
	for _, counts := range []struct{ target, running int }{{0, 0}, {3, 3}, {3, 4}} {
		_, observed := capacityFixture()
		state := capacityCheck(t, capacityState{}, observed, false)
		observed.Now = observed.Now.Add(observed.Quiet)
		observed.AcceptedDelivery = observed.Now
		state = capacityCheck(t, state, observed, false)
		observed.Target, observed.Running = counts.target, counts.running
		state = capacityCheck(t, state, observed, false)
		observed.Now = observed.Now.Add(time.Minute)
		state = capacityCheck(t, state, observed, false)
		if !state.DeficitSince.IsZero() {
			t.Fatal("non-deficit retained quiet interval")
		}
		observed.Target, observed.Running = 3, 1
		state = capacityCheck(t, state, observed, false)
		observed.Now = observed.Now.Add(observed.Quiet)
		capacityCheck(t, state, observed, true)
	}
}

func TestCapacityResetAndDeliveryAtSameInstant(t *testing.T) {
	_, observed := capacityFixture()
	state := capacityCheck(t, capacityState{}, observed, false)
	observed.Now = observed.Now.Add(observed.Quiet)
	observed.HumanInput = observed.Now
	observed.AcceptedDelivery = observed.Now
	state = capacityCheck(t, state, observed, false)
	observed.Now = observed.Now.Add(observed.Quiet)
	capacityCheck(t, state, observed, false)
}

func TestCapacityRecoveryAtDeliveryInstant(t *testing.T) {
	_, observed := capacityFixture()
	state := capacityCheck(t, capacityState{}, observed, false)
	observed.Now = observed.Now.Add(observed.Quiet)
	observed.AcceptedDelivery = observed.Now
	state = capacityCheck(t, state, observed, false)
	observed.Running = observed.Target
	state = capacityCheck(t, state, observed, false)
	observed.Running = 1
	state = capacityCheck(t, state, observed, false)
	observed.Now = observed.Now.Add(observed.Quiet)
	// The repeated delivery belongs to the previous deficit, even though
	// the recovery and new deficit were observed at its exact timestamp.
	state = capacityCheck(t, state, observed, true)
	observed.AcceptedDelivery = observed.Now
	state = capacityCheck(t, state, observed, false)
	observed.Now = observed.Now.Add(observed.Quiet)
	capacityCheck(t, state, observed, false)
}
