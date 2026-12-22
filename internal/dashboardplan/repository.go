// Package dashboardplan stores private, unverified dashboard route intent.
// It is not wired into setup, authorization, networking or link issuance.
package dashboardplan

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/instance"
)

var (
	ErrInvalid  = errors.New("dashboard route plans: invalid non-secret request")
	ErrBinding  = errors.New("dashboard route plans: request binding does not match")
	ErrConflict = errors.New("dashboard route plans: revision or configuration changed")
	ErrInactive = errors.New("dashboard route plans: request is cancelled or expired")
	ErrStorage  = errors.New("dashboard route plans: private storage unavailable")
	ErrLocked   = errors.New("dashboard route plans: repository already open")
	ErrFull     = errors.New("dashboard route plans: retained request capacity reached")
)

const (
	Unverified  = "unverified"
	Cancelled   = "cancelled"
	Expired     = "expired"
	maxRequests = 256
	maxLifetime = 30 * 24 * time.Hour
)

// Binding contains domain-separated SHA-256 fingerprints of stable non-secret
// instance, scope and requester identities, never credentials or bearer tokens.
// The trusted caller must authenticate and authorize the current requester and
// derive these values itself. Matching a fingerprint grants no access.
type Binding struct {
	Instance  string `json:"instance"`
	Scope     string `json:"scope"`
	Requester string `json:"requester"`
}

// Request contains only intent and bounded metadata. ID is a caller-supplied
// cryptographically random 128-bit lowercase hex idempotency key, local to this
// instance. Callers must not derive IDs from predictable inputs. Revision starts
// at one. State is never readiness or approval; Plan.Status stays unverified,
// including after cancellation/expiry. Terminal requests cannot be revived.
type Request struct {
	ID        string                       `json:"id"`
	Binding   Binding                      `json:"binding"`
	Revision  uint64                       `json:"revision"`
	Plan      instance.RemoteDashboardPlan `json:"plan"`
	State     string                       `json:"state"`
	ExpiresMS int64                        `json:"expires_ms"`
}

// Status contains no plan and makes no freshness/readiness/approval claim. It
// lets a bound caller recover a revision after a lost reply or uncertain write.
type Status struct {
	ID        string
	Revision  uint64
	State     string
	ExpiresMS int64
}

func statusOf(p Request) Status { return Status{p.ID, p.Revision, p.State, p.ExpiresMS} }

// Repository holds an exclusive process lock until Close and serializes its
// goroutines. A second opener is refused, not allowed to write a stale snapshot.
// Storage must be a dedicated private directory owned by the trusted caller;
// this does not sandbox a hostile process running as that same OS user.
// The bounded repository retains at most 256 requests, including terminal
// history. It returns ErrFull instead of deleting history and making old IDs
// reusable. Retention/compaction and caller admission policy belong to future
// integration; the caller must not bypass capacity by resetting storage.
type Repository struct {
	mu       sync.Mutex
	disk     *disk
	instance string
}

// Open opens an initialized repository in a dedicated 0700 directory. It never
// reads instance configuration or repairs existing files. instanceID is the
// trusted instance fingerprint, retained and checked on every reopen.
func Open(directory, instanceID string) (*Repository, error) {
	return open(directory, instanceID, false)
}

// Create explicitly initializes an empty, existing 0700 directory. An existing
// lock or journal is refused, including after interrupted initialization. Never
// fall back to Create when Open fails: missing history must not revive requests.
func Create(directory, instanceID string) (*Repository, error) {
	return open(directory, instanceID, true)
}

func open(directory, instanceID string, create bool) (*Repository, error) {
	if !hexID(instanceID, 64) {
		return nil, ErrInvalid
	}
	d, err := openDisk(directory, create)
	if err != nil {
		return nil, err
	}
	r := &Repository{disk: d, instance: instanceID}
	j, err := d.read()
	if create && errors.Is(err, errAbsent) {
		err = d.write(journal{Version: 1, Instance: instanceID, Requests: map[string]Request{}})
	} else if errors.Is(err, errAbsent) {
		err = ErrStorage
	} else if err == nil && j.Instance != instanceID {
		err = ErrBinding
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *Repository) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.disk == nil {
		return nil
	}
	err := r.disk.close()
	r.disk = nil
	return err
}

// Save validates the explicitly supplied plan against caller-supplied current
// configuration bytes, which are never retained. expected=0 creates a request;
// an identical retry is accepted only at the revision immediately produced by
// that save (including creation at revision one).
// Updates require the current revision and the original configuration version.
// Identical saves do not extend expiry or advance revision. A different source
// configuration requires a new request ID, not reuse of an old request.
func (r *Repository) Save(b Binding, id string, expected uint64, data []byte, plan instance.RemoteDashboardPlan, expires time.Time, now time.Time) (Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validBinding(b) || !hexID(id, 32) || !validTime(now) || !validTime(expires) || len(plan.Choice.URL) > 512 {
		return Request{}, ErrInvalid
	}
	if err := instance.ValidateRemoteDashboardPlan(data, plan); err != nil {
		if errors.Is(err, instance.ErrRemotePlanInvalid) {
			return Request{}, ErrInvalid
		}
		return Request{}, ErrConflict
	}
	j, err := r.read(b)
	if err != nil {
		return Request{}, err
	}
	p, exists := j.Requests[id]
	if exists {
		if p.Binding != b {
			return Request{}, ErrBinding
		}
		if p.Plan.BaseVersion != plan.BaseVersion {
			return Request{}, ErrConflict
		}
		if expected != p.Revision && !(expected < math.MaxUint64 && expected+1 == p.Revision && p.Plan == plan && p.ExpiresMS == expires.UnixMilli()) {
			return Request{}, ErrConflict
		}
		if p, err = r.expire(j, p, now); err != nil {
			return Request{}, err
		}
		if p.State != Unverified {
			return Request{}, ErrInactive
		}
		if p.Plan == plan && p.ExpiresMS == expires.UnixMilli() {
			return p, nil
		}
		// Lifetime belongs to the request, not its editable route choice.
		if p.ExpiresMS != expires.UnixMilli() || p.Revision == math.MaxUint64 {
			return Request{}, ErrConflict
		}
		p.Plan = plan
		p.Revision++
	} else {
		if expected != 0 {
			return Request{}, ErrConflict
		}
		if len(j.Requests) >= maxRequests {
			return Request{}, ErrFull
		}
		if expires.UnixMilli() <= now.UnixMilli() || expires.Sub(now) > maxLifetime {
			return Request{}, ErrInvalid
		}
		p = Request{ID: id, Binding: b, Revision: 1, Plan: plan, State: Unverified, ExpiresMS: expires.UnixMilli()}
	}
	j.Requests[id] = p
	if err := r.disk.write(j); err != nil {
		return Request{}, err
	}
	return p, nil
}

// Load resumes inspection of exactly one bound revision, not networking or
// approval. It returns cancelled/expired status with the unmodified plan. The
// trusted caller supplies fresh configuration and time on every operation.
// Observing expiry commits a terminal status and increments revision once.
func (r *Repository) Load(b Binding, id string, revision uint64, data []byte, now time.Time) (Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, p, err := r.lookupRevision(b, id, revision, now)
	if err != nil {
		return Request{}, err
	}
	p, err = r.expire(j, p, now)
	if err != nil {
		return Request{}, err
	}
	if instance.ValidateRemoteDashboardPlan(data, p.Plan) != nil {
		return Request{}, ErrConflict
	}
	return p, nil
}

// Cancel is revision-bound and durable. Repeating it at the current revision
// is idempotent; it never alters networking, access or the saved plan. Current
// source bytes are unnecessary because it returns metadata only, never a plan.
func (r *Repository) Cancel(b Binding, id string, revision uint64, now time.Time) (Status, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, p, err := r.lookupRevision(b, id, revision, now)
	if err != nil {
		return Status{}, err
	}
	p, err = r.expire(j, p, now)
	if err != nil {
		return Status{}, err
	}
	if p.State == Unverified {
		p, err = r.terminal(j, p, Cancelled)
	}
	if err != nil {
		return Status{}, err
	}
	return statusOf(p), nil
}

// Status returns bound metadata without requiring source bytes or an expected
// revision. It records expiry even when configuration changed, and is safe to
// repeat after a lost reply. It cannot resume or expose a different plan.
func (r *Repository) Status(b Binding, id string, now time.Time) (Status, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, p, err := r.lookup(b, id, now)
	if err != nil {
		return Status{}, err
	}
	p, err = r.expire(j, p, now)
	if err != nil {
		return Status{}, err
	}
	return statusOf(p), nil
}

func (r *Repository) read(b Binding) (journal, error) {
	if r.disk == nil {
		return journal{}, ErrStorage
	}
	if b.Instance != r.instance {
		return journal{}, ErrBinding
	}
	j, err := r.disk.read()
	if err != nil {
		return journal{}, ErrStorage
	}
	if j.Instance != r.instance {
		return journal{}, ErrBinding
	}
	return j, nil
}

func (r *Repository) lookup(b Binding, id string, now time.Time) (journal, Request, error) {
	if !validBinding(b) || !hexID(id, 32) || !validTime(now) {
		return journal{}, Request{}, ErrInvalid
	}
	j, err := r.read(b)
	if err != nil {
		return journal{}, Request{}, err
	}
	p, ok := j.Requests[id]
	if !ok || p.Binding != b {
		return journal{}, Request{}, ErrBinding
	}
	return j, p, nil
}

func (r *Repository) lookupRevision(b Binding, id string, revision uint64, now time.Time) (journal, Request, error) {
	if revision == 0 {
		return journal{}, Request{}, ErrInvalid
	}
	j, p, err := r.lookup(b, id, now)
	if err != nil {
		return journal{}, Request{}, err
	}
	if p.Revision != revision {
		return journal{}, Request{}, ErrConflict
	}
	return j, p, nil
}

func (r *Repository) expire(j journal, p Request, now time.Time) (Request, error) {
	if p.State == Unverified && now.UnixMilli() >= p.ExpiresMS {
		return r.terminal(j, p, Expired)
	}
	return p, nil
}

func (r *Repository) terminal(j journal, p Request, state string) (Request, error) {
	if p.Revision == math.MaxUint64 {
		return Request{}, ErrConflict
	}
	p.State = state
	p.Revision++
	j.Requests[p.ID] = p
	if err := r.disk.write(j); err != nil {
		return Request{}, err
	}
	return p, nil
}

func validTime(t time.Time) bool { return !t.IsZero() && t.UnixMilli() > 0 && t.Year() <= 9999 }
func validBinding(b Binding) bool {
	return hexID(b.Instance, 64) && hexID(b.Scope, 64) && hexID(b.Requester, 64)
}
func hexID(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
