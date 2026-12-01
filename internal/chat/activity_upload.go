package chat

import (
	"context"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// A failed optional upload allows ordinary chat past it. Later activity files
// wait for earlier ones to settle, retaining sequence order without putting
// ordinary replies behind the attachment retry loop.
func (o *Outbox) activityPredecessor(ctx context.Context, conv surface.Conversation, r pending, meta message) bool {
	if meta.Activity == nil {
		return false
	}
	var n int
	err := o.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_outbox WHERE client=? AND channel=? AND thread=? AND state='pending' AND event>=? AND (event<? OR (event=? AND part<?)) AND json_extract(message,'$.activity.start')=?`, o.Client, conv.Channel, conv.Thread, meta.Activity.Start, r.event, r.event, r.part, meta.Activity.Start).Scan(&n)
	return err != nil || n > 0
}

// Optional activity uploads get a finite attempt even if the service is slow.
// Keep the parent context for recording a timeout as a failed decoration, so
// the existing bounded retry policy releases the ordinary rows behind it.
func (o *Outbox) postActivity(ctx context.Context, conv surface.Conversation, key string, m surface.Message, part int) (surface.MessageRef, error) {
	if part >= streamActivityPart && part < streamActivityPart+maxActivityFiles || part >= activityPart && part < activityPart+maxActivityFiles {
		limited, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return o.Driver.Post(limited, conv, key, m)
	}
	return o.Driver.Post(ctx, conv, key, m)
}
