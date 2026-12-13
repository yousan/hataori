package claudecode

import "slices"

// directoryTrustInput contains normalized declarations from an ordinary folder
// dialog. Complete must attest that all declarations are present and the dialog
// is recognized; a partial or unknown dialog cannot become eligible. Recognition
// and normalization belong to the caller, not this policy.
type directoryTrustInput struct {
	Declarations []string
	Complete     bool
	HomeDialog   bool
}

// directoryTrustPolicy prepares the owner decision in #855 without answering a
// dialog. It has no runtime caller yet. Each declaration must be an approved
// directory or a recognized settings file and occur exactly in trustFiles.
// Unknown declarations and missing trust entries are returned in input order.
// Home dialogs and incomplete or empty inputs always refuse, even when the
// returned list is empty. Launch options such as confinement or omitting project
// settings cannot substitute for a trust entry in this ordinary-dialog policy.
func directoryTrustPolicy(input directoryTrustInput, trustFiles []string) (eligible bool, untrusted []string) {
	for _, declaration := range input.Declarations {
		known := false
		switch declaration {
		case ".claude/skills", ".claude/agents", ".claude/commands",
			".claude/settings.json", ".claude/settings.local.json":
			known = true
		}
		if !known || !slices.Contains(trustFiles, declaration) {
			untrusted = append(untrusted, declaration)
		}
	}
	return input.Complete && len(input.Declarations) > 0 && !input.HomeDialog && len(untrusted) == 0, untrusted
}
