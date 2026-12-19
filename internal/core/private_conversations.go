package core

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

// privateFromSession applies only to session/plugin callers, never the scope's
// people or dashboard. AsksIn is daemon-bound, not an argument a tool chooses.
// No privacy observation is cached: an unavailable client cannot reveal text.
func (a *api) privateFromSession(ctx context.Context, id control.ThreadID) (bool, error) {
	if (a.caller.AsksIn == 0 && !a.caller.OrdinaryOnly && a.caller.Limit == nil) || a.caller.AsksIn == id {
		return false, nil
	}
	kind, err := a.c.Kind(ctx, id)
	if err != nil {
		return false, err
	}
	if !kind.Confined() {
		return false, nil
	}
	links, err := a.c.links(ctx, id)
	if err != nil {
		return false, err
	}
	if len(links) == 0 {
		return true, nil
	}
	for _, l := range links {
		if l.Opened {
			continue
		}
		p, ok := a.c.Owners[l.Client].(control.LinkPrivacy)
		if !ok {
			return true, nil
		}
		private, err := p.PrivateLink(ctx, l.LinkRef)
		if err != nil || private {
			return true, nil
		}
	}
	return false, nil
}
