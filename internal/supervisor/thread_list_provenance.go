package supervisor

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

// Revision identifies the authoritative listing snapshot, and changes whenever
// its current conversation, last turn, retained output or title association
// changes. ProvenanceRevision independently identifies one coherent policy
// snapshot covering ALL referenced producers: own/inherited/scope-held marks
// and the availability/completeness of their evidence. Every such change must
// advance it, even when no producer or listing association changes. Neither
// revision may be a timestamp or a provider conversation ID. The caller captures
// ThreadInfo, associations and policy versions together.
type threadListSnapshot struct {
	Scope              string
	Thread             control.ThreadID
	Kind               control.ThreadKind
	Revision           uint64
	ProvenanceRevision uint64
}

// Conversation is a stable daemon-owned incarnation key, not a provider's
// reusable current conversation ID. Turn zero identifies the current
// conversation as a whole; retained text always names its positive producer
// turn. A title may have a different producing thread in the same scope.
type threadListProducer struct {
	Scope        string
	Thread       control.ThreadID
	Conversation string
	Turn         int64
}

type threadListProvenanceSource struct {
	Snapshot   threadListSnapshot
	Current    threadListProducer
	LastTurn   threadListProducer
	LastOutput threadListProducer
	Title      threadListProducer
}

type threadListProvenanceRole string

const (
	threadListCurrent    threadListProvenanceRole = "current"
	threadListLastTurn   threadListProvenanceRole = "last-turn"
	threadListLastOutput threadListProvenanceRole = "last-output"
	threadListTitle      threadListProvenanceRole = "title"
)

type threadListProvenanceQuery struct {
	Snapshot threadListSnapshot
	Role     threadListProvenanceRole
	Producer threadListProducer
}

// Each component must be explicitly known. Effective marks include inherited
// worker provenance and held-file scope policy, not just a conversation's own
// durable mark. These are normalized policy facts, not mark DB or wire fields.
type threadListProducerMarks struct {
	Own       listProvenance
	Inherited listProvenance
	ScopeHeld listProvenance
}

type threadListProvenanceRecord struct {
	Query threadListProvenanceQuery
	Marks threadListProducerMarks
}

// The reader must atomically verify the exact snapshot and producer association
// for this role, including the shared provenance revision, refusing stale
// policy versions or missing evidence. All four roles must use that one policy
// snapshot, not independently current mark reads. It must never
// substitute a current conversation for a retained producer. The resolver checks
// the receipt too, but cannot establish authority if its reader invents facts.
type threadListProvenanceReader func(context.Context, threadListProvenanceQuery) (threadListProvenanceRecord, error)

// resolveThreadListFacts is intentionally unwired and fetches no text. The caller
// authorizes scope separately and uses the result only with the same ThreadInfo
// snapshot. Missing/unknown/conflicting evidence cannot permit full metadata.
// It neither stores marks nor duplicates the existing projection's rendering.
func resolveThreadListFacts(ctx context.Context, source threadListProvenanceSource, read threadListProvenanceReader) threadListFacts {
	s := source.Snapshot
	if ctx.Err() != nil || read == nil || s.Scope == "" || s.Thread <= 0 || s.Revision == 0 || s.ProvenanceRevision == 0 {
		return threadListFacts{}
	}
	queries := []threadListProvenanceQuery{
		{s, threadListCurrent, source.Current},
		{s, threadListLastTurn, source.LastTurn},
		{s, threadListLastOutput, source.LastOutput},
		{s, threadListTitle, source.Title},
	}
	// Validate all associations before asking the reader anything.
	for _, q := range queries {
		p := q.Producer
		if p.Scope != s.Scope || p.Thread <= 0 || p.Conversation == "" ||
			(q.Role == threadListCurrent && (p.Thread != s.Thread || p.Turn != 0)) ||
			(q.Role != threadListCurrent && p.Turn <= 0) ||
			((q.Role == threadListLastTurn || q.Role == threadListLastOutput) && p.Thread != s.Thread) {
			return threadListFacts{}
		}
	}
	seen := make(map[threadListProducer]threadListProducerMarks)
	var marks [4]listProvenance
	for i, q := range queries {
		if ctx.Err() != nil {
			return threadListFacts{}
		}
		r, err := read(ctx, q)
		if err != nil || r.Query != q || ctx.Err() != nil {
			return threadListFacts{}
		}
		if prior, ok := seen[q.Producer]; ok && prior != r.Marks {
			return threadListFacts{}
		}
		seen[q.Producer] = r.Marks
		marks[i] = combineThreadListMarks(r.Marks.Own, r.Marks.Inherited, r.Marks.ScopeHeld)
	}
	kind := listProvenanceUnknown
	switch s.Kind {
	case control.KindOrdinary, control.KindSupervisor, control.KindConversation:
		kind = listProvenanceClear
	case control.KindLookup:
		kind = listProvenanceRestricted
	}
	return threadListFacts{CurrentMark: marks[0], LastTurnMark: combineThreadListMarks(marks[1], marks[2]), LookupKind: kind, MarkedTitle: marks[3]}
}

func combineThreadListMarks(marks ...listProvenance) listProvenance {
	result := listProvenanceClear
	for _, mark := range marks {
		if mark == listProvenanceRestricted {
			return listProvenanceRestricted
		}
		if mark != listProvenanceClear {
			result = listProvenanceUnknown
		}
	}
	return result
}
