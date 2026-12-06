package supervisor

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/surface"
)

// ReferenceResolver supplies current authority and normalized read outcomes for
// one driver/account. Authorize must authorize the exact reference, including
// its conversation. Read must report deleted/unreadable explicitly; transport
// failures remain errors. Neither callback may infer authority from a reference.
type ReferenceResolver struct {
	Authorize func(context.Context, surface.MessageRef) error
	Read      func(context.Context, surface.MessageRef) (ReferenceFact, error)
}

// ResolveMessageReferences resolves only a missing explicit reply, then runs the
// existing planner. Trigger, Recent and any supplied Reply must already be
// authorized normalized facts from the same driver/account. A reference already
// supplied in Recent (even unavailable) or Reply never causes another read.
// Forwards, files, previews, URLs and replies of the fetched message cannot cause
// further reads. The result selects sources; it does not quote/deliver text,
// record input, change marks or satisfy the parent's trust and authority gates.
func ResolveMessageReferences(ctx context.Context, in ReferenceInput, resolver ReferenceResolver) ([]ReferenceEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	plan, err := PlanMessageReferences(in)
	if err != nil {
		return nil, err
	}
	if in.Trigger.ReplyTo == nil || in.Reply != nil {
		return plan, nil
	}
	ref := *in.Trigger.ReplyTo
	for _, fact := range in.Recent {
		if fact.Ref == ref {
			return plan, nil
		}
	}
	if resolver.Authorize == nil || resolver.Read == nil {
		return nil, errors.New("reference resolution: missing authority or reader")
	}
	if err := resolver.Authorize(ctx, ref); err != nil {
		return nil, fmt.Errorf("reference resolution: authorization failed: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fact, err := resolver.Read(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("reference resolution: read failed: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fact.Ref != ref || fact.State == ReferenceUnresolved {
		return nil, errors.New("reference resolution: unbound or unresolved read outcome")
	}
	if err := validReferenceFact(fact); err != nil {
		return nil, err
	}
	in.Reply = &fact
	return PlanMessageReferences(in)
}
