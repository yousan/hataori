package supervisor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// Normalized association/provenance policy inputs, not service/agent captures.
func listProvenanceFixture() (threadListProvenanceSource, control.ThreadInfo) {
	source := threadListProvenanceSource{
		Snapshot:   threadListSnapshot{Scope: "scope", Thread: 42, Kind: control.KindConversation, Revision: 7, ProvenanceRevision: 11},
		Current:    threadListProducer{Scope: "scope", Thread: 42, Conversation: "new-incarnation"},
		LastTurn:   threadListProducer{Scope: "scope", Thread: 42, Conversation: "new-incarnation", Turn: 12},
		LastOutput: threadListProducer{Scope: "scope", Thread: 42, Conversation: "old-incarnation", Turn: 4},
		Title:      threadListProducer{Scope: "scope", Thread: 50, Conversation: "title-incarnation", Turn: 3},
	}
	const marker = "RETAINED-PRIVATE-METADATA"
	info := control.ThreadInfo{ID: 42, Kind: control.KindConversation, State: control.Asleep, Title: marker, Last: marker, Model: marker, Effort: marker, Repo: marker}
	return source, info
}

func clearListProducerMarks() threadListProducerMarks {
	return threadListProducerMarks{Own: listProvenanceClear, Inherited: listProvenanceClear, ScopeHeld: listProvenanceClear}
}

func TestResolveThreadListExactProducers(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindOrdinary, control.KindSupervisor, control.KindConversation} {
		source, info := listProvenanceFixture()
		source.Snapshot.Kind = kind
		info.Kind = kind
		before := source
		var gotQueries []threadListProvenanceQuery
		read := func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
			gotQueries = append(gotQueries, q)
			return threadListProvenanceRecord{q, clearListProducerMarks()}, nil
		}
		facts := resolveThreadListFacts(context.Background(), source, read)
		want := threadListFacts{listProvenanceClear, listProvenanceClear, listProvenanceClear, listProvenanceClear}
		if facts != want {
			t.Fatalf("clear evidence restricted: %+v", facts)
		}
		entry := projectThreadList(info, facts)
		if entry.Metadata == nil || entry.Metadata.Title != info.Title || entry.Metadata.Last != info.Last {
			t.Fatalf("lost clean metadata: %+v", entry)
		}
		expected := []threadListProvenanceQuery{
			{source.Snapshot, threadListCurrent, source.Current}, {source.Snapshot, threadListLastTurn, source.LastTurn},
			{source.Snapshot, threadListLastOutput, source.LastOutput}, {source.Snapshot, threadListTitle, source.Title},
		}
		if !reflect.DeepEqual(gotQueries, expected) || source != before {
			t.Fatalf("changed producer/snapshot: %+v", gotQueries)
		}
	}
}

func TestResolveThreadListEffectiveMarks(t *testing.T) {
	for _, role := range []threadListProvenanceRole{threadListCurrent, threadListLastTurn, threadListLastOutput, threadListTitle} {
		for _, component := range []string{"Own", "Inherited", "ScopeHeld"} {
			for _, mark := range []listProvenance{listProvenanceRestricted, listProvenanceUnknown, 255} {
				t.Run(fmt.Sprintf("%s/%s/%d", role, component, mark), func(t *testing.T) {
					source, info := listProvenanceFixture()
					read := func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
						m := clearListProducerMarks()
						if q.Role == role {
							reflect.ValueOf(&m).Elem().FieldByName(component).SetUint(uint64(mark))
						}
						return threadListProvenanceRecord{q, m}, nil
					}
					facts := resolveThreadListFacts(context.Background(), source, read)
					assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
				})
			}
		}
	}
	for _, kind := range []control.ThreadKind{control.KindLookup, "", "future-kind"} {
		source, info := listProvenanceFixture()
		source.Snapshot.Kind = kind
		info.Kind = kind
		facts := resolveThreadListFacts(context.Background(), source, func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
			return threadListProvenanceRecord{q, clearListProducerMarks()}, nil
		})
		if facts.LookupKind == listProvenanceClear {
			t.Fatal("lookup/unknown kind resolved clear")
		}
		assertRestrictedThreadList(t, projectThreadList(info, facts), kind, info.Last)
	}
}

func TestResolveThreadListReplacementAndLaterCleanTurn(t *testing.T) {
	for _, role := range []threadListProvenanceRole{threadListLastTurn, threadListLastOutput, threadListTitle} {
		source, info := listProvenanceFixture()
		marked := map[threadListProvenanceRole]threadListProducer{threadListLastTurn: source.LastTurn, threadListLastOutput: source.LastOutput, threadListTitle: source.Title}[role]
		for replacement := 0; replacement < 3; replacement++ {
			source.Snapshot.Revision++
			source.Current.Conversation = fmt.Sprintf("clean-replacement-%d", replacement)
			// Later clean turns do not change the retained output/title's producer.
			if role != threadListLastTurn {
				source.LastTurn.Conversation = source.Current.Conversation
				source.LastTurn.Turn++
			}
			read := func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
				m := clearListProducerMarks()
				if q.Producer == marked {
					m.Own = listProvenanceRestricted
				}
				return threadListProvenanceRecord{q, m}, nil
			}
			facts := resolveThreadListFacts(context.Background(), source, read)
			if facts.CurrentMark != listProvenanceClear {
				t.Fatal("replacement current conversation should be clean")
			}
			assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
		}
	}
}

func TestResolveThreadListInvalidAssociations(t *testing.T) {
	cases := []string{"scope", "thread", "revision", "provenance-revision", "current-missing", "current-scope", "current-thread", "current-turn", "last-turn-missing", "last-turn-scope", "last-turn-thread", "last-turn-zero", "output-missing", "output-scope", "output-thread", "output-zero", "title-missing", "title-scope", "title-zero", "missing-reader", "cancel-before"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			source, info := listProvenanceFixture()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "scope":
				source.Snapshot.Scope = ""
			case "thread":
				source.Snapshot.Thread = 0
			case "revision":
				source.Snapshot.Revision = 0
			case "provenance-revision":
				source.Snapshot.ProvenanceRevision = 0
			case "current-missing":
				source.Current.Conversation = ""
			case "current-scope":
				source.Current.Scope = "other"
			case "current-thread":
				source.Current.Thread++
			case "current-turn":
				source.Current.Turn = 1
			case "last-turn-missing":
				source.LastTurn.Conversation = ""
			case "last-turn-scope":
				source.LastTurn.Scope = "other"
			case "last-turn-thread":
				source.LastTurn.Thread++
			case "last-turn-zero":
				source.LastTurn.Turn = 0
			case "output-missing":
				source.LastOutput.Conversation = ""
			case "output-scope":
				source.LastOutput.Scope = "other"
			case "output-thread":
				source.LastOutput.Thread++
			case "output-zero":
				source.LastOutput.Turn = 0
			case "title-missing":
				source.Title.Conversation = ""
			case "title-scope":
				source.Title.Scope = "other"
			case "title-zero":
				source.Title.Turn = 0
			case "cancel-before":
				cancel()
			}
			calls := 0
			var read threadListProvenanceReader = func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
				calls++
				return threadListProvenanceRecord{q, clearListProducerMarks()}, nil
			}
			if name == "missing-reader" {
				read = nil
			}
			facts := resolveThreadListFacts(ctx, source, read)
			if facts != (threadListFacts{}) || calls != 0 {
				t.Fatalf("invalid association was resolved: %+v, calls %d", facts, calls)
			}
			assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
		})
	}
}

func TestResolveThreadListUnknownStaleOrConflictingEvidence(t *testing.T) {
	for _, role := range []threadListProvenanceRole{threadListCurrent, threadListLastTurn, threadListLastOutput, threadListTitle} {
		for _, mode := range []string{"error", "missing", "stale-revision", "stale-provenance-revision", "wrong-target", "wrong-kind", "wrong-role", "cross-scope", "wrong-turn", "substitute-current", "cancel"} {
			t.Run(fmt.Sprintf("%s/%s", role, mode), func(t *testing.T) {
				source, info := listProvenanceFixture()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				read := func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
					r := threadListProvenanceRecord{q, clearListProducerMarks()}
					if q.Role != role {
						return r, nil
					}
					switch mode {
					case "error":
						return r, errors.New(info.Last)
					case "missing":
						return threadListProvenanceRecord{}, nil
					case "stale-revision":
						r.Query.Snapshot.Revision--
					case "stale-provenance-revision":
						r.Query.Snapshot.ProvenanceRevision--
					case "wrong-target":
						r.Query.Snapshot.Thread++
					case "wrong-kind":
						r.Query.Snapshot.Kind = control.KindLookup
					case "wrong-role":
						r.Query.Role = "unrelated"
					case "cross-scope":
						r.Query.Producer.Scope = "other"
					case "wrong-turn":
						r.Query.Producer.Turn++
					case "substitute-current":
						r.Query.Producer = source.Current
						r.Query.Producer.Conversation = "different-current"
					case "cancel":
						cancel()
					}
					return r, nil
				}
				facts := resolveThreadListFacts(ctx, source, read)
				if facts != (threadListFacts{}) {
					t.Fatalf("accepted unverifiable receipt: %+v", facts)
				}
				assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
			})
		}
	}
	source, info := listProvenanceFixture()
	source.LastOutput = source.LastTurn
	for _, conflict := range []bool{false, true} {
		facts := resolveThreadListFacts(context.Background(), source, func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
			m := clearListProducerMarks()
			if conflict && q.Role == threadListLastOutput {
				m.Inherited = listProvenanceRestricted
			}
			return threadListProvenanceRecord{q, m}, nil
		})
		if conflict {
			if facts != (threadListFacts{}) {
				t.Fatal("conflicting evidence was accepted")
			}
			assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
		} else if projectThreadList(info, facts).Metadata == nil {
			t.Fatal("consistent repeated producer was refused")
		}
	}
	// A reader observes replacement between lookups and refuses the stale snapshot.
	source, info = listProvenanceFixture()
	revision := source.Snapshot.Revision
	facts := resolveThreadListFacts(context.Background(), source, func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
		if q.Snapshot.Revision != revision {
			return threadListProvenanceRecord{}, errors.New("stale")
		}
		revision++
		return threadListProvenanceRecord{q, clearListProducerMarks()}, nil
	})
	assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
}

func TestResolveThreadListPolicyOnlyTransition(t *testing.T) {
	for _, change := range []string{"own-mark", "inherited-mark", "scope-held-mark", "evidence-availability"} {
		t.Run(change, func(t *testing.T) {
			source, info := listProvenanceFixture()
			original := source
			livePolicy := source.Snapshot.ProvenanceRevision
			currentMarks := clearListProducerMarks()
			titleAvailable := change != "evidence-availability"
			calls := 0
			read := func(_ context.Context, q threadListProvenanceQuery) (threadListProvenanceRecord, error) {
				calls++
				marks := clearListProducerMarks()
				if q.Role == threadListCurrent {
					marks = currentMarks
				}
				if q.Role == threadListTitle && !titleAvailable {
					marks.Own = listProvenanceUnknown
				}
				receipt := q
				// Reader reports the actual coherent policy version; an old requested
				// snapshot cannot silently acquire clear facts from the new policy.
				receipt.Snapshot.ProvenanceRevision = livePolicy
				r := threadListProvenanceRecord{receipt, marks}
				if calls == 1 {
					// No producer, listing revision or ThreadInfo association changes.
					// Only policy/evidence changes between the first and second receipt.
					switch change {
					case "own-mark":
						currentMarks.Own = listProvenanceRestricted
					case "inherited-mark":
						currentMarks.Inherited = listProvenanceRestricted
					case "scope-held-mark":
						currentMarks.ScopeHeld = listProvenanceRestricted
					case "evidence-availability":
						// Initially the older title lacks evidence. When it becomes available,
						// a scope hold begins, so there was never an all-clear policy snapshot.
						currentMarks.ScopeHeld = listProvenanceRestricted
						titleAvailable = true
					}
					livePolicy++
				}
				return r, nil
			}
			facts := resolveThreadListFacts(context.Background(), source, read)
			if facts != (threadListFacts{}) || calls != 2 || source != original {
				t.Fatalf("mixed policy snapshots: %+v, calls %d", facts, calls)
			}
			assertRestrictedThreadList(t, projectThreadList(info, facts), info.Kind, info.Last)
		})
	}
}
