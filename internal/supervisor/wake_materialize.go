package supervisor

import (
	"context"
	"errors"
	"slices"

	"github.com/yousan/hataori/internal/control"
)

// wakeDestination identifies one immutable destination incarnation. Generation
// must change on replacement, even if a provider reuses its conversation ID.
// These are normalized caller facts, not provider IDs resolved by this seam.
type wakeDestination struct {
	Scope        string
	Thread       control.ThreadID
	Conversation string
	Generation   uint64
}

type wakeGroupText struct {
	Destination wakeDestination
	Items       []wakeItemText
}

type wakeItemText struct {
	Item WakeItem
	Text string
}

// Callbacks must atomically check the exact binding when performing their
// operation, and refuse a stale incarnation; none may resolve "current" instead.
// Authorize checks current destination authority, Mark durably records every
// supplied origin before returning success, and Read reads only its exact item.
// The returned binding/item are receipts, checked before any text is returned.
// The caller serializes replacement with these operations (or uses conditional
// storage operations). Rechecking alone cannot provide that atomicity.
type wakeMaterializer struct {
	Authorize func(context.Context, wakeDestination) error
	Mark      func(context.Context, wakeDestination, WakeGroup) (wakeDestination, error)
	Read      func(context.Context, wakeDestination, WakeItem) (wakeDestination, wakeItemText, error)
}

// materializeWakeGroup is intentionally unwired: no wake is sent and no store
// or agent operation is implemented here. It returns no partial text on any
// failure. Clean groups never invoke Mark and cannot contain outside items.
func materializeWakeGroup(ctx context.Context, destination wakeDestination, group WakeGroup, callbacks wakeMaterializer) (wakeGroupText, error) {
	refuse := func() (wakeGroupText, error) {
		return wakeGroupText{}, errors.New("wake materialization: binding, provenance or operation could not be verified")
	}
	if ctx.Err() != nil || destination.Scope == "" || destination.Thread <= 0 ||
		destination.Conversation == "" || destination.Generation == 0 || group.Target != destination.Thread ||
		len(group.Items) == 0 || callbacks.Authorize == nil || callbacks.Read == nil {
		return refuse()
	}
	groups, err := PartitionWakeItems(group.Items)
	if err != nil || len(groups) != 1 || groups[0].Target != group.Target || groups[0].Provenance != group.Provenance {
		return refuse()
	}
	// Own all input storage before calling external code. Partition coalesces
	// identical replays while retaining exact event/producer/destination facts.
	group = groups[0]
	if err := callbacks.Authorize(ctx, destination); err != nil || ctx.Err() != nil {
		return refuse()
	}
	if group.Provenance == WakeOutside {
		if callbacks.Mark == nil {
			return refuse()
		}
		markGroup := group
		markGroup.Items = slices.Clone(group.Items)
		receipt, err := callbacks.Mark(ctx, destination, markGroup)
		if err != nil || receipt != destination || ctx.Err() != nil {
			return refuse()
		}
	}
	out := wakeGroupText{Destination: destination}
	for _, item := range group.Items {
		if ctx.Err() != nil {
			return refuse()
		}
		if err := callbacks.Authorize(ctx, destination); err != nil || ctx.Err() != nil {
			return refuse()
		}
		binding, text, err := callbacks.Read(ctx, destination, item)
		if err != nil || binding != destination || text.Item != item || ctx.Err() != nil {
			return refuse()
		}
		out.Items = append(out.Items, text)
	}
	// Refuse a replacement/authority change during the final read as well.
	if err := callbacks.Authorize(ctx, destination); err != nil || ctx.Err() != nil {
		return refuse()
	}
	return out, nil
}
