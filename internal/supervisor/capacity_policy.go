package supervisor

import "time"

// capacityState belongs to one scope. The caller retains it between observations;
// this helper neither persists it nor schedules or sends a wake.
type capacityState struct {
	DeficitSince time.Time
	LastWake     time.Time
	LastReset    time.Time
	LastAccepted time.Time
	// DeficitAccepted is cleared on recovery; LastAccepted remains a
	// watermark so replay cannot charge an old delivery to a new deficit.
	DeficitAccepted time.Time
}

// capacityObservation contains scalar facts, not events to consume. Wake is the
// latest wake of any kind, HumanInput and WorkerStart reset hourly suppression,
// and AcceptedDelivery is a capacity wake accepted by the eventual receiver.
// A candidate, budget hold or failed send must not populate AcceptedDelivery.
// The caller supplies nonzero, nondecreasing Now and authoritative observations
// no later than Now. Repeated or older facts do not restart an interval.
type capacityObservation struct {
	Now              time.Time
	Quiet            time.Duration
	Target           int
	Running          int
	Wake             time.Time
	HumanInput       time.Time
	WorkerStart      time.Time
	AcceptedDelivery time.Time
}

// reduceCapacity returns at most one eligible candidate. Eligibility grants no
// budget bypass: the caller must still apply all delivery gates. An undelivered
// candidate stays eligible for retry until another observation changes policy.
// Human input or a worker start clears the hour, but only a wake restarts quiet.
// If a reset and accepted delivery have the same timestamp, delivery wins;
// scalar timestamps cannot establish an order within that instant.
func reduceCapacity(state capacityState, observed capacityObservation) (capacityState, bool) {
	newAcceptance := observed.AcceptedDelivery.After(state.LastAccepted)
	state.LastAccepted = laterCapacityTime(state.LastAccepted, observed.AcceptedDelivery)
	state.LastWake = laterCapacityTime(state.LastWake, observed.Wake)
	state.LastWake = laterCapacityTime(state.LastWake, state.LastAccepted)
	state.LastReset = laterCapacityTime(state.LastReset, observed.HumanInput)
	state.LastReset = laterCapacityTime(state.LastReset, observed.WorkerStart)
	if observed.Target <= 0 || observed.Running >= observed.Target {
		state.DeficitSince = time.Time{}
		state.DeficitAccepted = time.Time{}
		return state, false
	}
	if state.DeficitSince.IsZero() {
		state.DeficitSince = observed.Now
	}
	if newAcceptance && !state.LastAccepted.Before(state.DeficitSince) {
		state.DeficitAccepted = state.LastAccepted
	}
	quietSince := laterCapacityTime(state.DeficitSince, state.LastWake)
	if observed.Now.Before(quietSince.Add(observed.Quiet)) {
		return state, false
	}
	if !state.DeficitAccepted.IsZero() && !state.LastReset.After(state.DeficitAccepted) &&
		observed.Now.Before(state.DeficitAccepted.Add(time.Hour)) {
		return state, false
	}
	return state, true
}

func laterCapacityTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
