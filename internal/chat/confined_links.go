package chat

import (
	"context"
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// confinement is resolved at delivery, including for rows queued before an
// upgrade and edits after restart. The link identifies the source thread;
// the channel showing it cannot grant a different repository allowlist.
func (o *Outbox) confinement(ctx context.Context, link int64, repositories map[string][]string) (*surface.ConfinedPost, error) {
	if link == 0 {
		return nil, nil // unlinked daemon output, including private dashboard links
	}
	var kind control.ThreadKind
	var scope string
	if err := o.Store.DB.QueryRowContext(ctx, `SELECT t.kind, t.scope FROM links l JOIN threads t ON t.id = l.thread_id WHERE l.id = ?`, link).Scan(&kind, &scope); err != nil {
		return nil, fmt.Errorf("chat: cannot determine post confinement: %w", err)
	}
	if kind == control.KindOrdinary {
		return nil, nil
	}
	if !kind.Confined() {
		return nil, fmt.Errorf("chat: unknown post thread kind")
	}
	return &surface.ConfinedPost{Repositories: slices.Clone(repositories[scope])}, nil
}
