package desktopstate

import (
	"context"
	"errors"
)

// UpdateSelectionSnapshot is an authoritative observation, not a root pathname
// or PID. Revision must change for every relevant instance/selection/intent
// change, including changes away and back to the same values.
type UpdateSelectionSnapshot struct {
	Instance  string
	Revision  string
	Selection Selection
}

// UpdateSelectionCandidate names one immutable, versioned executable and its
// verified release identity. No field grants permission to start a daemon.
type UpdateSelectionCandidate struct {
	Identity string
	Version  string
	Binary   string
}

// UpdateSelectionProof is supplied by authoritative verification performed
// inside the serialization boundary. False includes unknown/incomplete facts.
// Database and Hosts cover the current database and the complete host set.
type UpdateSelectionProof struct {
	Snapshot  UpdateSelectionSnapshot
	Candidate UpdateSelectionCandidate
	Verified  bool
	Database  bool
	Hosts     bool
}

// UpdateSelectionGuard is deliberately unwired. Serialize must synchronously
// call its function once while excluding all changes to the instance, intent,
// selection, candidate bytes and compatibility facts until Commit returns.
// Read and Verify must obtain fresh authoritative facts in that same boundary.
// All action callbacks receive the original caller context, so serialization
// cannot detach cancellation. Serialize must return callback errors too.
// Commit atomically compares expected and changes only the versioned selection,
// preserving its supplied intent. It must retain old data and binaries, perform
// no Start/Stop, rollback or process kill, and honor cancellation before mutation.
// A commit error may have an uncertain outcome; callers must reconcile, not retry.
type UpdateSelectionGuard struct {
	Serialize func(context.Context, func() error) error
	Read      func(context.Context) (UpdateSelectionSnapshot, error)
	Verify    func(context.Context, UpdateSelectionSnapshot, UpdateSelectionCandidate) (UpdateSelectionProof, error)
	Commit    func(context.Context, UpdateSelectionSnapshot, UpdateSelectionCandidate, Selection) error
}

var ErrUpdateSelectionRefused = errors.New("desktop: update selection refused; reconcile authoritative state")

// Select revalidates a prepared update against the exact current revision and
// desired intent. It never calls State.Select or a lifecycle controller itself.
func (g UpdateSelectionGuard) Select(ctx context.Context, expected UpdateSelectionSnapshot, candidate UpdateSelectionCandidate) error {
	if g.Serialize == nil || g.Read == nil || g.Verify == nil || g.Commit == nil ||
		expected.Instance == "" || expected.Revision == "" || validSelection(expected.Selection) != nil ||
		candidate.Identity == "" || validSelection(Selection{Intent: Stopped, Version: candidate.Version, Binary: candidate.Binary}) != nil {
		return ErrUpdateSelectionRefused
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	entered := false
	var actionErr error
	err := g.Serialize(ctx, func() (result error) {
		defer func() { actionErr = result }()
		if entered {
			return ErrUpdateSelectionRefused
		}
		entered = true
		if ctx.Err() != nil {
			return ErrUpdateSelectionRefused
		}
		current, err := g.Read(ctx)
		if err != nil || current != expected {
			return ErrUpdateSelectionRefused
		}
		proof, err := g.Verify(ctx, current, candidate)
		if err != nil || proof.Snapshot != current || proof.Candidate != candidate || !proof.Verified || !proof.Database || !proof.Hosts {
			return ErrUpdateSelectionRefused
		}
		// Also catch a changed read or a verifier that observed a replacement.
		latest, err := g.Read(ctx)
		if err != nil || latest != current || ctx.Err() != nil {
			return ErrUpdateSelectionRefused
		}
		next := current.Selection
		next.Version, next.Binary = candidate.Version, candidate.Binary
		return g.Commit(ctx, current, candidate, next)
	})
	if actionErr != nil {
		return actionErr
	}
	if err == nil && !entered {
		return ErrUpdateSelectionRefused
	}
	return err
}
