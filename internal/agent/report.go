package agent

// ReportIdentity is non-sensitive adapter metadata. Version must be a known
// CLI version, never a command path, probe error or arbitrary CLI output.
// An empty version means unknown; reporting must not launch an agent to learn it.
type ReportIdentity struct {
	Name    string
	Version string
}

// ReportDescriber optionally supplies identity and an existing CLI observation.
// An observation need not date from the failure; the reporter checks machine
// provenance before using it. Adapters with no known version leave it empty.
type ReportDescriber interface {
	ReportIdentity() ReportIdentity
}
