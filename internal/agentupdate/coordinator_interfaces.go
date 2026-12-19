package agentupdate

import "context"

// ArtifactID is a content digest, not a version string or certification. Only
// fixed-size identities and typed reasons cross the coordinator's status API.
type ArtifactID [32]byte

// Release is adapter discovery output. Its bounded metadata stays private to
// the installer/store; neither discovery nor a successful install certifies it.
type Release struct {
	ID      ArtifactID
	Version string
	OS      string
	Arch    string
}

// Installer owns trusted discovery and provider-specific installation only.
// Install must respect Stage.MaxBytes and may write only to Stage.Directory.
// Both methods must observe cancellation. An install already in progress may
// finish after cancellation, but only in its unselected private stage.
type Installer interface {
	Discover(context.Context) (Release, error)
	Install(context.Context, Release, Stage) error
}

// Stage is issued by Store, never by an adapter or workspace. Token is opaque;
// Directory is not exposed in status. The store enforces the quota even if an
// installer misbehaves; passing MaxBytes alone is not a filesystem boundary.
type Stage struct {
	Token     ArtifactID
	Directory string
	MaxBytes  int64
}

// Selections are independently maintained immutable slot references. Zero
// means absent. A confined selection can originate only in the trusted store's
// receipt validation, never in Installer output. LastWorking is maintained by
// the eventual launch integration, not inferred from a successful promotion.
type Selections struct {
	Current      ArtifactID
	Confined     ArtifactID
	LastWorking  ArtifactID
	LastVerified ArtifactID
}

type SelectionKind uint8

const (
	OrdinarySelection SelectionKind = iota
	ConfinedSelection
)

// Lease pins the immutable launch object and its dependencies until Release.
// The launch integration must use that exact object, including for resumes.
// It must not resolve the current selection again during a running session.
type Lease interface {
	ID() ArtifactID
	Release()
}

// Store is an injected trusted storage boundary, implemented by #1467. Every
// method must observe its bounded context; selections/acquisition/publication
// must serialize across processes too. No filesystem implementation is supplied
// here, and same-principal filesystem access is not a certification boundary.
//
// Begin reserves a quota-enforced private stage, at most one per adapter,
// including sealed but unselected candidates and leftovers after a crash.
// Validate checks actual contents against the release identity and seals a
// complete immutable candidate without selecting it. Neither operation can
// change any selection. Discard removes only private staging (including sealed
// unpublished candidates), never selected slots, leases or rollback references;
// it is idempotent. Failed Begin must leave no unaccounted partial reservation.
//
// PromoteOrdinary atomically changes Current only. On error all selections must
// remain unchanged. Only this adapter's validated immutable candidate with the
// given ID may be published. It must preserve Confined, LastVerified and LastWorking,
// even when a candidate has no confinement receipt. It cannot execute artifacts.
// Read/ordinary Acquire require source/content integrity, not a confinement
// receipt. Confined Acquire additionally requires an independently trusted
// receipt; a missing/invalid confined object must not prevent ordinary use.
// Acquire pins the actual validated object without a path replacement race.
// There is no fallback
// from a missing confined selection to an ordinary or external executable.
// Methods must refuse already-canceled contexts before starting any new I/O.
type Store interface {
	Begin(context.Context, string, int64) (Stage, error)
	Validate(context.Context, string, Release, Stage) error
	Discard(context.Context, string, Stage) error
	PromoteOrdinary(context.Context, string, ArtifactID) error
	Read(context.Context, string) (Selections, error)
	Acquire(context.Context, string, SelectionKind) (Lease, error)
}
