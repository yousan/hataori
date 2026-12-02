package agent

// ReportIdentity is non-sensitive adapter metadata. Version must be a known
// CLI version, never a command path, probe error or arbitrary CLI output.
// An empty version means unknown; reporting must not launch an agent to learn it.
type ReportIdentity struct {
	Name    string
	Version string
}

// ReportDescriber optionally supplies identity for a local failure draft.
// Adapters that cannot establish the failing CLI's version leave it empty.
type ReportDescriber interface {
	ReportIdentity() ReportIdentity
}
