package chat

import (
	"context"
	"time"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// SubscriptionRefused uses a daemon-start key and does not reply to a synthetic
// service message. No rejected input or account metadata is posted.
func (f *FrontEnd) SubscriptionRefused(ctx context.Context, scope, key string) error {
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_notices(client,channel,message,received_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, f.Name, scope, key, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT rowid FROM chat_notices WHERE client=? AND channel=? AND message=?`, f.Name, scope, key).Scan(&n); err != nil {
			return err
		}
		return f.Outbox.WriteTx(ctx, tx, Row{Event: 0, Part: -(1 << 40) - int(n), Conv: surface.Conversation{Channel: scope}, Message: surface.Message{Text: core.SubscriptionNotice}})
	})
	if err == nil {
		f.Outbox.Wake()
	}
	return err
}
