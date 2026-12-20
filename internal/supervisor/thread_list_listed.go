package supervisor

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/yousan/hataori/internal/control"
)

// listings numbers list_threads calls: each call's threads are one snapshot,
// taken by one Threads call, and this is its revision for the resolver.
var listings atomic.Uint64

// The producers a listed ThreadInfo names. The daemon reads each one's marks
// from its store for every Threads call (protocol 4.11 and 4.15), so none of
// them comes from this process's memory.
const (
	listedCurrent  = "current"   // Outside: the conversation the current session uses
	listedLastTurn = "last-turn" // LastOutside: the thread's last turn
	listedLastText = "last-text" // LastTextOutside: the turn that wrote Last
	listedOwn      = "own"       // TitleOutside: the thread's own conversation, which took the first input
)

// listedProvenance is the provenance source of one listed thread, and the
// reader that answers it from the marks the daemon gave with that thread.
// The daemon records every mark it knows as a conversation's mark (a held
// message a wake carries marks that wake's conversation), so there is no
// inherited or scope-held mark apart from them.
func listedProvenance(scope string, revision uint64, t control.ThreadInfo) (threadListProvenanceSource, threadListProvenanceReader) {
	snapshot := threadListSnapshot{Scope: scope, Thread: t.ID, Kind: t.Kind, Revision: revision, ProvenanceRevision: revision}
	// A thread with no turn has no retained output; its first turn stands
	// for the producer, with the last turn's mark, which is none.
	turn := max(int64(t.Turns), 1)
	producer := func(conversation string, turn int64) threadListProducer {
		return threadListProducer{Scope: t.Scope, Thread: t.ID, Conversation: conversation, Turn: turn}
	}
	source := threadListProvenanceSource{
		Snapshot:   snapshot,
		Current:    producer(listedCurrent, 0),
		LastTurn:   producer(listedLastTurn, turn),
		LastOutput: producer(listedLastText, turn),
		Title:      producer(listedOwn, 1),
	}
	marks := map[threadListProvenanceRole]struct {
		producer threadListProducer
		marks    []control.OutsideText
	}{
		threadListCurrent:    {source.Current, t.Outside},
		threadListLastTurn:   {source.LastTurn, t.LastOutside},
		threadListLastOutput: {source.LastOutput, t.LastTextOutside},
		threadListTitle:      {source.Title, t.TitleOutside},
	}
	read := func(ctx context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
		m, ok := marks[q.Role]
		if !ok || q.Snapshot != snapshot || q.Producer != m.producer {
			return threadListProvenanceRecord{}, errors.New("not this listing's producer")
		}
		own := listProvenanceClear
		if len(m.marks) != 0 {
			own = listProvenanceRestricted
		}
		return threadListProvenanceRecord{Query: q, Marks: threadListProducerMarks{Own: own, Inherited: listProvenanceClear, ScopeHeld: listProvenanceClear}}, nil
	}
	return source, read
}

// listedEntry is how list_threads shows t: in full, or by number, kind and
// state alone when text from outside marks it or its provenance is unknown.
func listedEntry(ctx context.Context, scope string, revision uint64, t control.ThreadInfo) threadListEntry {
	source, read := listedProvenance(scope, revision, t)
	return projectThreadList(t, resolveThreadListFacts(ctx, source, read))
}
