package chat

import "errors"

// FileRootObservation describes a caller's canonical identity AND containment
// proof. Zero, ambiguity and unsupported observations are never permission.
type FileRootObservation uint8

const (
	FileRootUnknown FileRootObservation = iota
	FileRootVerified
	FileRootAmbiguous
)

// FileRootIdentity contains opaque directory identities, never path components.
// A verified Lineage is the COMPLETE ancestry from a filesystem namespace root
// to this directory, inclusive. The caller must establish that each identity
// names one directory, every alias has the same identity/ancestry, and distinct
// namespace roots are disjoint. Missing ancestors, uncertain mounts, aliases or
// containment must NOT be marked verified. This helper cannot prove these facts.
// Identities must be nonsecret handles: neither paths nor file content.
type FileRootIdentity struct {
	Lineage     []string
	Observation FileRootObservation
}

type ConfinedFileRootPurpose uint8

const (
	ConfinedFileRootUnspecified ConfinedFileRootPurpose = iota
	ConfinedFileRootRead
	ConfinedFileRootPublish
)

// ConfinedFileRoot separates read access from explicit publication permission.
type ConfinedFileRoot struct {
	Identity FileRootIdentity
	Purpose  ConfinedFileRootPurpose
}

// ConfinedPrivateFileRoots is supplied independently of candidate purposes.
// Both lists must be nonempty and complete for the session, including private
// trees reachable through other names. An absent or unverified exclusion fails
// closed; this planner does not infer that an empty list means no private data.
type ConfinedPrivateFileRoots struct {
	Attachments []FileRootIdentity
	State       []FileRootIdentity
}

// ErrConfinedFileRoots contains no caller-supplied identity, path or content.
var ErrConfinedFileRoots = errors.New("confined file roots cannot be verified for publication")

// PlanConfinedFileRoots selects opaque root identities, in candidate order,
// only for a confined session. Ordinary workers must bypass this helper and
// retain their existing FileRoots policy. There is no session-mode fallback.
//
// This is pure planning, not an authorization or filesystem check. A caller
// must independently obtain trustworthy canonical/alias/containment facts and
// the complete private exclusions, then map selected identities back to roots.
// It must not pass untrusted agent claims as verified observations. No roots are
// returned on refusal, including when a later candidate fails. A publishable
// ancestor of a private tree is refused whole, never trimmed by textual prefix.
// The existing fileRows/copyFile checks remain authoritative at use time; this
// plan supplies no read-only agent capability and enables no publication path.
func PlanConfinedFileRoots(roots []ConfinedFileRoot, private ConfinedPrivateFileRoots) ([]string, error) {
	if len(private.Attachments) == 0 || len(private.State) == 0 {
		return nil, ErrConfinedFileRoots
	}

	// A canonical directory cannot have two parents or be both a namespace
	// root and a descendant. Validate even read-only and excluded observations
	// so contradictory aliases cannot hide behind an unselected purpose.
	parents := make(map[string]string)
	validate := func(identity FileRootIdentity) bool {
		if identity.Observation != FileRootVerified || len(identity.Lineage) == 0 {
			return false
		}
		seen := make(map[string]bool)
		parent := ""
		for _, id := range identity.Lineage {
			if id == "" || seen[id] {
				return false
			}
			if prior, ok := parents[id]; ok && prior != parent {
				return false
			}
			parents[id] = parent
			seen[id] = true
			parent = id
		}
		return true
	}

	var exclusions []FileRootIdentity
	exclusions = append(exclusions, private.Attachments...)
	exclusions = append(exclusions, private.State...)
	for _, identity := range exclusions {
		if !validate(identity) {
			return nil, ErrConfinedFileRoots
		}
	}
	for _, root := range roots {
		if !validate(root.Identity) || (root.Purpose != ConfinedFileRootRead && root.Purpose != ConfinedFileRootPublish) {
			return nil, ErrConfinedFileRoots
		}
	}

	var selected []string
	seen := make(map[string]bool)
	for _, root := range roots {
		if root.Purpose != ConfinedFileRootPublish {
			continue
		}
		for _, excluded := range exclusions {
			if fileRootAncestor(root.Identity, excluded) || fileRootAncestor(excluded, root.Identity) {
				return nil, ErrConfinedFileRoots
			}
		}
		id := root.Identity.Lineage[len(root.Identity.Lineage)-1]
		if !seen[id] {
			selected = append(selected, id)
			seen[id] = true
		}
	}
	return selected, nil
}

func fileRootAncestor(parent, child FileRootIdentity) bool {
	if len(parent.Lineage) > len(child.Lineage) {
		return false
	}
	for i, id := range parent.Lineage {
		if child.Lineage[i] != id {
			return false
		}
	}
	return true
}
