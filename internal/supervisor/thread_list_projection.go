package supervisor

import "github.com/yousan/hataori/internal/control"

// listProvenance is a normalized fact supplied by a future authoritative
// caller. Its zero value (and every unknown value) withholds metadata.
type listProvenance uint8

const (
	listProvenanceUnknown listProvenance = iota
	listProvenanceClear
	listProvenanceRestricted
)

type threadListFacts struct {
	// CurrentMark includes effective scope-held and inherited worker marks,
	// not only the thread's current conversation's own durable mark.
	CurrentMark listProvenance
	// LastTurnMark is clear only when both the thread's last turn and the
	// producer of retained Last text are known unmarked, including effective
	// inherited worker/scope-held marks, even after replacement.
	LastTurnMark listProvenance
	LookupKind   listProvenance
	MarkedTitle  listProvenance
}

// threadListEntry deliberately does not embed or retain ThreadInfo. A
// restricted value holds only these three facts, even when formatted with fmt.
type threadListEntry struct {
	Number   control.ThreadID    `json:"number"`
	Kind     control.ThreadKind  `json:"kind"`
	State    control.State       `json:"state"`
	Metadata *threadListMetadata `json:"metadata,omitempty"`
}

// Only the existing listing's metadata is projected. Chat names have separate
// author provenance and are never inferred safe from a title's provenance.
type threadListMetadata struct {
	Title     string            `json:"title,omitempty"`
	Last      string            `json:"last,omitempty"`
	Repo      string            `json:"repo,omitempty"`
	Agent     string            `json:"agent,omitempty"`
	Model     string            `json:"model,omitempty"`
	Effort    string            `json:"effort,omitempty"`
	StartedBy control.Principal `json:"started_by"`
	Updated   string            `json:"updated"`
}

// projectThreadList's caller must first authorize the thread's scope and
// resolve durable current/last-turn/title provenance (listedEntry).
// This helper records no mark and grants no read access. Clear lookup evidence
// must agree with a shipped non-lookup kind; legacy/unknown kinds stay restricted.
func projectThreadList(t control.ThreadInfo, facts threadListFacts) threadListEntry {
	out := threadListEntry{Number: t.ID, Kind: t.Kind, State: t.State}
	if facts.CurrentMark != listProvenanceClear || facts.LastTurnMark != listProvenanceClear ||
		facts.LookupKind != listProvenanceClear || facts.MarkedTitle != listProvenanceClear {
		return out
	}
	switch t.Kind {
	case control.KindOrdinary, control.KindSupervisor, control.KindConversation:
	default:
		return out
	}
	out.Metadata = &threadListMetadata{
		Title: t.Title, Last: t.Last, Repo: repository(t.Repo), Agent: t.Agent,
		Model: t.Model, Effort: t.Effort, StartedBy: t.StartedBy,
		Updated: t.Updated.UTC().Format("2006-01-02 15:04Z"),
	}
	return out
}
