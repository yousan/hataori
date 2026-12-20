package agentupdate

import (
	"context"
	"time"
)

// Reason is both the public failure and the nonsecret status vocabulary. Never
// wrap provider/store errors: they may contain credentials, URLs or CLI output.
type Reason string

const (
	ReasonNone       Reason = ""
	ReasonUnknown    Reason = "unknown_adapter"
	ReasonInvalid    Reason = "invalid_configuration"
	ReasonDisabled   Reason = "disabled"
	ReasonBusy       Reason = "busy"
	ReasonStopped    Reason = "stopped"
	ReasonCanceled   Reason = "canceled"
	ReasonTimeout    Reason = "timeout"
	ReasonDiscovery  Reason = "discovery_failed"
	ReasonStaging    Reason = "staging_failed"
	ReasonInstall    Reason = "installation_failed"
	ReasonValidation Reason = "validation_failed"
	ReasonPromotion  Reason = "promotion_failed"
	ReasonCleanup    Reason = "staging_cleanup_failed"
	ReasonSelection  Reason = "selection_unavailable"
)

func (r Reason) Error() string { return string(r) }

// Options bounds the complete attempt (including retries and backoff), cleanup
// and selection operations. Zero fields use defaults. Staging quota enforcement
// belongs to Store, not to an advisory installer argument alone.
type Options struct {
	Timeout        time.Duration
	CleanupTimeout time.Duration
	Attempts       int
	Backoff        time.Duration
	MaxBackoff     time.Duration
	MaxStageBytes  int64
}

func (o Options) defaults() Options {
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Minute
	}
	if o.CleanupTimeout == 0 {
		o.CleanupTimeout = 10 * time.Second
	}
	if o.Attempts == 0 {
		o.Attempts = 3
	}
	if o.Backoff == 0 {
		o.Backoff = time.Second
	}
	if o.MaxBackoff == 0 {
		o.MaxBackoff = time.Minute
	}
	if o.MaxStageBytes == 0 {
		o.MaxStageBytes = 512 << 20
	}
	return o
}

type Registration struct {
	Policy    AdapterPolicy
	Installer Installer
}

// Status contains no adapter metadata, error text, paths or release URLs.
// Selection identities come from Store; Candidate is only an untrusted digest.
type Status struct {
	Selections
	Candidate ArtifactID
	Active    bool
	Attempt   int
	RetryAt   time.Time
	Blocked   Reason
}

type updateState struct {
	Registration
	generation     uint64
	cancel         context.CancelFunc
	done           chan struct{}
	status         Status
	cleanupBlocked bool
}

// Coordinator has no scheduler, config reader or adapter-specific dependencies.
// Calls to Update coalesce by refusing a second active request for that adapter.
// publication serializes policy invalidation, promotion and launch acquisition.
// mu protects only short state operations, never storage I/O. Store must also
// serialize immutable selection publication across processes.
type Coordinator struct {
	mu          coordinatorLock
	publication coordinatorLock
	policy      Policy
	store       Store
	options     Options
	adapters    map[string]*updateState
	closed      bool
}

// A channel lock makes waits cancellable, including when a selection operation
// reaches its deadline while another operation is publishing a slot.
type coordinatorLock chan struct{}

func (m coordinatorLock) Lock()   { m <- struct{}{} }
func (m coordinatorLock) Unlock() { <-m }
func (m coordinatorLock) lockContext(ctx context.Context) bool {
	select {
	case m <- struct{}{}:
		if ctx.Err() == nil {
			return true
		}
		m.Unlock()
	case <-ctx.Done():
	}
	return false
}

func NewCoordinator(policy Policy, registrations map[string]Registration, store Store, options Options) (*Coordinator, error) {
	o := options.defaults()
	if store == nil || o.Timeout <= 0 || o.Timeout > 30*time.Minute ||
		o.CleanupTimeout <= 0 || o.CleanupTimeout > time.Minute ||
		o.Attempts < 1 || o.Attempts > 5 || o.Backoff <= 0 ||
		o.MaxBackoff < o.Backoff || o.MaxBackoff > time.Minute ||
		o.MaxStageBytes < 1 || o.MaxStageBytes > 4<<30 {
		return nil, ReasonInvalid
	}
	c := &Coordinator{mu: make(coordinatorLock, 1), publication: make(coordinatorLock, 1), policy: policy, store: store, options: o, adapters: make(map[string]*updateState, len(registrations))}
	for name, r := range registrations {
		if name == "" || r.Installer == nil {
			return nil, ReasonInvalid
		}
		c.adapters[name] = &updateState{Registration: r}
	}
	return c, nil
}

// SetPolicy and SetAdapterPolicy are operator-side seams, not requester APIs.
// Any change invalidates old work, including a disable followed by re-enable.
// An already committed promotion remains selected; leases are never released.
func (c *Coordinator) SetPolicy(p Policy) {
	c.publication.Lock()
	defer c.publication.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.policy == p {
		return
	}
	c.policy = p
	for _, a := range c.adapters {
		c.invalidate(a)
	}
}

func (c *Coordinator) SetAdapterPolicy(name string, p AdapterPolicy) error {
	c.publication.Lock()
	defer c.publication.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.adapters[name]
	if !ok {
		return ReasonUnknown
	}
	if a.Policy != p {
		a.Policy = p
		c.invalidate(a)
	}
	return nil
}

// Caller holds mu. Publication re-checks generation and closed under mu while it
// holds the publication lock, so no stage can publish after invalidation unless
// it passed that check before; a noncooperative installer can finish only into
// private staging. Policy setters also hold publication, so they return only
// after such an already-started publication; Close joins it instead.
func (c *Coordinator) invalidate(a *updateState) {
	a.generation++
	if a.cancel != nil {
		a.cancel()
	}
	a.status.Candidate = ArtifactID{}
	a.status.RetryAt = time.Time{}
	a.status.Blocked = ReasonNone
}

func (c *Coordinator) permitted(ctx context.Context, a *updateState, generation uint64) Reason {
	if c.closed {
		return ReasonStopped
	}
	if a.generation != generation || !c.policy.Automatic(a.Policy) {
		return ReasonDisabled
	}
	if ctx.Err() == context.DeadlineExceeded {
		return ReasonTimeout
	}
	if ctx.Err() != nil {
		return ReasonCanceled
	}
	return ReasonNone
}

func (c *Coordinator) check(ctx context.Context, a *updateState, generation uint64) Reason {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.permitted(ctx, a, generation)
}

// Update runs synchronously. Backends must honor cancellation; no timed-out
// goroutine is abandoned to perform concurrent I/O in a later attempt. A stage
// that takes time to stop keeps this adapter busy until it has been discarded.
func (c *Coordinator) Update(parent context.Context, name string) error {
	ctx, cancel := context.WithTimeout(parent, c.options.Timeout)
	defer cancel()
	if !c.mu.lockContext(ctx) {
		if ctx.Err() == context.DeadlineExceeded {
			return ReasonTimeout
		}
		return ReasonCanceled
	}
	a, ok := c.adapters[name]
	if !ok {
		c.mu.Unlock()
		return ReasonUnknown
	}
	if c.closed {
		c.mu.Unlock()
		return ReasonStopped
	}
	if !c.policy.Automatic(a.Policy) {
		c.mu.Unlock()
		return ReasonDisabled
	}
	if a.done != nil {
		c.mu.Unlock()
		return ReasonBusy
	}
	if a.cleanupBlocked {
		c.mu.Unlock()
		return ReasonCleanup
	}
	a.cancel, a.done = cancel, make(chan struct{})
	a.status = Status{Active: true}
	generation := a.generation
	c.mu.Unlock()

	reason := c.run(ctx, name, a, generation)
	c.mu.Lock()
	if a.generation == generation {
		a.status.Blocked = reason
	}
	a.status.Active = false
	a.status.Candidate = ArtifactID{}
	a.status.RetryAt = time.Time{}
	cancel()
	close(a.done)
	a.cancel, a.done = nil, nil
	c.mu.Unlock()
	if reason != ReasonNone {
		return reason
	}
	return nil
}

func (c *Coordinator) run(ctx context.Context, name string, a *updateState, generation uint64) Reason {
	backoff := c.options.Backoff
	for attempt := 1; attempt <= c.options.Attempts; attempt++ {
		if reason := c.check(ctx, a, generation); reason != ReasonNone {
			return reason
		}
		c.mu.Lock()
		a.status.Attempt = attempt
		a.status.RetryAt = time.Time{}
		c.mu.Unlock()
		reason := c.attempt(ctx, name, a, generation)
		if invalid := c.check(ctx, a, generation); invalid != ReasonNone {
			return invalid
		}
		if reason == ReasonNone || reason == ReasonCleanup || attempt == c.options.Attempts {
			return reason
		}
		c.mu.Lock()
		// Policy may have changed since check; never restore invalidated status.
		if invalid := c.permitted(ctx, a, generation); invalid != ReasonNone {
			c.mu.Unlock()
			return invalid
		}
		a.status.Blocked = reason
		a.status.RetryAt = time.Now().Add(backoff)
		c.mu.Unlock()
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return c.check(ctx, a, generation)
		case <-timer.C:
		}
		backoff = min(backoff*2, c.options.MaxBackoff)
	}
	return ReasonNone
}

func validRelease(r Release) bool {
	return r.ID != (ArtifactID{}) && len(r.Version) > 0 && len(r.Version) <= 128 &&
		len(r.OS) > 0 && len(r.OS) <= 32 && len(r.Arch) > 0 && len(r.Arch) <= 32
}

func (c *Coordinator) attempt(ctx context.Context, name string, a *updateState, generation uint64) (result Reason) {
	r, err := a.Installer.Discover(ctx)
	if err != nil || !validRelease(r) {
		return ReasonDiscovery
	}
	c.mu.Lock()
	if reason := c.permitted(ctx, a, generation); reason != ReasonNone {
		c.mu.Unlock()
		return reason
	}
	a.status.Candidate = r.ID
	c.mu.Unlock()
	stage, err := c.store.Begin(ctx, name, c.options.MaxStageBytes)
	if err != nil {
		return ReasonStaging
	}
	defer func() {
		// Cleanup has its own finite budget after update cancellation. A failure
		// quarantines this adapter, preventing repeated private-stage buildup.
		cleanup, cancel := context.WithTimeout(context.Background(), c.options.CleanupTimeout)
		defer cancel()
		err := c.store.Discard(cleanup, name, stage)
		c.mu.Lock()
		a.status.Candidate = ArtifactID{}
		if err != nil {
			a.cleanupBlocked = true
			result = ReasonCleanup
		}
		c.mu.Unlock()
	}()
	if stage.Token == (ArtifactID{}) || stage.Directory == "" || stage.MaxBytes <= 0 || stage.MaxBytes > c.options.MaxStageBytes {
		return ReasonStaging
	}
	if reason := c.check(ctx, a, generation); reason != ReasonNone {
		return reason
	}
	if err := a.Installer.Install(ctx, r, stage); err != nil {
		return ReasonInstall
	}
	if reason := c.check(ctx, a, generation); reason != ReasonNone {
		return reason
	}
	if err := c.store.Validate(ctx, name, r, stage); err != nil {
		return ReasonValidation
	}
	// This check and atomic publication share the policy/launch lock. Checking
	// before acquiring it would permit a stale stage to publish after disable.
	if !c.publication.lockContext(ctx) {
		if ctx.Err() == context.DeadlineExceeded {
			return ReasonTimeout
		}
		return ReasonCanceled
	}
	defer c.publication.Unlock()
	if reason := c.check(ctx, a, generation); reason != ReasonNone {
		return reason
	}
	if err := c.store.PromoteOrdinary(ctx, name, r.ID); err != nil {
		return ReasonPromotion
	}
	return ReasonNone
}

// Status reads trusted selection identities together with transient state.
func (c *Coordinator) Status(parent context.Context, name string) (Status, error) {
	ctx, cancel := context.WithTimeout(parent, c.options.Timeout)
	defer cancel()
	if !c.publication.lockContext(ctx) {
		return Status{}, ReasonSelection
	}
	defer c.publication.Unlock()
	c.mu.Lock()
	a, ok := c.adapters[name]
	if !ok {
		c.mu.Unlock()
		return Status{}, ReasonUnknown
	}
	s := a.status
	if c.closed {
		s.Blocked = ReasonStopped
	} else if !c.policy.Automatic(a.Policy) {
		s.Blocked = ReasonDisabled
	} else if a.cleanupBlocked {
		s.Blocked = ReasonCleanup
	}
	c.mu.Unlock()
	selections, err := c.store.Read(ctx, name)
	if err != nil {
		return s, ReasonSelection
	}
	s.Selections = selections
	return s, nil
}

// Acquire selects and pins under the same lock as promotion. Updates and policy
// changes never release an existing lease. Confined acquisition is delegated
// only to the trusted store, with no adapter/workspace certification input.
func (c *Coordinator) Acquire(parent context.Context, name string, kind SelectionKind) (Lease, error) {
	ctx, cancel := context.WithTimeout(parent, c.options.Timeout)
	defer cancel()
	if !c.publication.lockContext(ctx) {
		return nil, ReasonSelection
	}
	defer c.publication.Unlock()
	c.mu.Lock()
	stopped := c.closed
	c.mu.Unlock()
	if _, ok := c.adapters[name]; !ok {
		return nil, ReasonUnknown
	}
	if stopped {
		return nil, ReasonStopped
	}
	if kind != OrdinarySelection && kind != ConfinedSelection {
		return nil, ReasonSelection
	}
	lease, err := c.store.Acquire(ctx, name, kind)
	if err != nil {
		return nil, ReasonSelection
	}
	return lease, nil
}

// Close stops admission and invalidates and cancels all work before it waits for
// anything, then joins it. The caller's context bounds only the join, so Close
// cancels even when ctx is already done. nil means every update has finished.
// ReasonCanceled means work is canceled but joining is incomplete: a replacement
// daemon must not start automatic work yet, and calling Close again continues
// the join. Close does not wait for the publication lock: a publication that
// passed its final check before Close may still commit, and joining waits for
// it. Existing leases remain usable and are owned by their sessions.
func (c *Coordinator) Close(ctx context.Context) error {
	c.mu.Lock()
	c.closed = true
	var pending []<-chan struct{}
	for _, a := range c.adapters {
		c.invalidate(a)
		if a.done != nil {
			pending = append(pending, a.done)
		}
	}
	c.mu.Unlock()
	for _, done := range pending {
		// Prefer a finished update over a done context, so a full join is
		// reported as one even when ctx was done on entry.
		select {
		case <-done:
			continue
		default:
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ReasonCanceled
		}
	}
	return nil
}
