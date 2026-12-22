package supervisor

import (
	"errors"

	"github.com/yousan/hataori/internal/control"
)

// WakeProvenance is an explicit fact about the originating item/turn, never
// inferred from the thread's current agent conversation. Zero is unknown.
type WakeProvenance uint8

const (
	WakeProvenanceUnknown WakeProvenance = iota
	WakeClean
	WakeOutside
)

// WakeItemID identifies a normalized item within one instance's event stream.
// Position is a shipped control.Event.Pos, not a timestamp. Part distinguishes
// multiple items normalized from the same event; zero is a valid first part.
// The caller must assign stable parts and keep different instances separate.
type WakeItemID struct {
	Position uint64
	Part     uint32
}

// WakeOrigin is the thread/turn that produced the supplied item, including a
// reminder's creator. Replacing an agent conversation must not rewrite it.
type WakeOrigin struct {
	Thread control.ThreadID
	Turn   int64
}

// WakeItem carries normalized attribution only, not text or a live mark lookup.
// The caller owns resolution of origin, provenance and destination. This helper
// neither assigns/clears marks nor establishes permission to deliver anything.
type WakeItem struct {
	ID         WakeItemID
	Origin     WakeOrigin
	Target     control.ThreadID
	Provenance WakeProvenance
}

// WakeGroup contains items for one destination and one explicit provenance.
// Items retain caller order, not a sort by event position or origin. Groups
// appear in first-seen order; this is not a delivery or worker ordering policy.
type WakeGroup struct {
	Target     control.ThreadID
	Provenance WakeProvenance
	Items      []WakeItem
}

type wakePartitionKey struct {
	target     control.ThreadID
	provenance WakeProvenance
}

// PartitionWakeItems groups supplied facts without mixing destinations or clean
// and outside text. Each accepted identity occurs exactly once: identical
// duplicates coalesce; conflicting target, provenance or origin refuses the
// entire batch. Unknown/incomplete attribution also refuses, never becoming
// clean. No group is returned on error, and output never aliases input slices.
// This planner is not wired into wake/reminder/session integration.
func PartitionWakeItems(items []WakeItem) ([]WakeGroup, error) {
	seen := make(map[WakeItemID]WakeItem)
	groups := make(map[wakePartitionKey]int)
	var out []WakeGroup
	for _, item := range items {
		if item.ID.Position == 0 || item.Target <= 0 || item.Origin.Thread <= 0 || item.Origin.Turn <= 0 {
			return nil, errors.New("wake partition: incomplete item attribution")
		}
		if item.Provenance != WakeClean && item.Provenance != WakeOutside {
			return nil, errors.New("wake partition: unknown provenance")
		}
		if prior, ok := seen[item.ID]; ok {
			if prior != item {
				return nil, errors.New("wake partition: conflicting item identity")
			}
			continue
		}
		seen[item.ID] = item
		key := wakePartitionKey{target: item.Target, provenance: item.Provenance}
		i, ok := groups[key]
		if !ok {
			i = len(out)
			groups[key] = i
			out = append(out, WakeGroup{Target: item.Target, Provenance: item.Provenance})
		}
		out[i].Items = append(out[i].Items, item)
	}
	return out, nil
}
