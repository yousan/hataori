package supervisor

import "errors"

// heldReleasePress is a normalized authenticated interaction, not a wire payload.
// Actor and Explicit come from the trusted interaction handler. Request carries
// every value from the displayed button, including its revision; callers must
// never fill missing fields from the latest request.
type heldReleasePress struct {
	Actor    string
	Explicit bool
	Request  heldContentRequest
}

// heldReleaseAuthority is the current central authorization result, not a new
// role policy. Human excludes bots and supervisors; MayRelease excludes guests,
// revoked access and people who cannot release in Scope. Unknown facts deny.
type heldReleaseAuthority struct {
	Actor      string
	Scope      string
	Human      bool
	MayRelease bool
}

type heldReleaseDisplay struct {
	Request         heldContentRequest
	CompleteLiteral bool
}

// heldReleaseAdmission supplies trusted, synchronous callbacks. Serialize must
// call its body exactly once, without retries, while excluding authorization
// changes/revocation, request replacement, display invalidation, content changes
// and competing consumption. All callbacks run within that same boundary.
// Independent locks for these resources do not satisfy this contract.
//
// Load supplies authoritative current state and retained consumed history.
// Authorize queries central authority now for the authenticated actor and scope.
// Display attests complete literal path/content presentation for this exact
// request, not merely that a message was sent. Observe reads authoritative bytes.
// Consume commits the supplied next history before returning success, atomically
// or with fail-closed recovery on an uncertain write. None of these callbacks may
// reenter admission or mutate the other protected facts. No callback releases a
// file. Persistence, actual surface proof and eventual release are integration
// obligations; an admission result is never a reusable release capability.
type heldReleaseAdmission struct {
	Serialize func(func() error) error
	Load      func(heldContentRequest) (heldFreshnessState, error)
	Authorize func(heldReleasePress) (heldReleaseAuthority, error)
	Display   func(heldContentRequest) (heldReleaseDisplay, error)
	Observe   func(heldContentRequest) (heldContentObservation, error)
	Consume   func(heldFreshnessState) error
}

// admitHeldReleaseRequest checks the exact human request before invoking Consume.
// Fresh means only that this admission's consumption succeeded; it does not
// release content, clear a mark, or authorize any later operation. Errors and
// other results grant nothing, and are never permission to retry consumption.
func admitHeldReleaseRequest(press heldReleasePress, callbacks heldReleaseAdmission) (heldFreshnessResult, error) {
	if callbacks.Serialize == nil || callbacks.Load == nil || callbacks.Authorize == nil ||
		callbacks.Display == nil || callbacks.Observe == nil || callbacks.Consume == nil {
		return heldContentRefused, errors.New("held release: missing admission callback")
	}
	result := heldContentRefused
	calls := 0
	err := callbacks.Serialize(func() error {
		calls++
		if calls != 1 {
			return errors.New("held release: serialization body repeated")
		}
		if !press.Explicit || press.Actor == "" || !press.Request.valid() {
			return nil
		}
		state, err := callbacks.Load(press.Request)
		if err != nil {
			return err
		}
		// Bind before querying authority; neither a new current request nor a
		// returned display may substitute any field of the original press.
		if !state.valid() || state.Current != press.Request {
			return nil
		}
		authority, err := callbacks.Authorize(press)
		if err != nil {
			return err
		}
		if authority.Actor != press.Actor || authority.Scope != press.Request.Scope || !authority.Human || !authority.MayRelease {
			return nil
		}
		display, err := callbacks.Display(press.Request)
		if err != nil {
			return err
		}
		if !display.CompleteLiteral || display.Request != press.Request {
			return nil
		}
		observed, err := callbacks.Observe(press.Request)
		if err != nil {
			return err
		}
		next, freshness := reduceHeldFreshness(state, press.Request, observed)
		if freshness != heldContentFresh {
			result = freshness
			return nil
		}
		if err := callbacks.Consume(next); err != nil {
			return err
		}
		result = heldContentFresh
		return nil
	})
	if calls != 1 {
		return heldContentRefused, errors.New("held release: serialization body must run exactly once")
	}
	if err != nil {
		return heldContentRefused, err
	}
	return result, nil
}
