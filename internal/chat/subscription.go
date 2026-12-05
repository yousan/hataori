package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// SubscriptionStartupNotice records changes in the owner's startup warning.
// Empty text records a clear set without posting. Immutable notice rows keep
// prior outbox identities intact; a return to an older set is a new transition.
func (f *FrontEnd) SubscriptionStartupNotice(ctx context.Context, text string) error {
	conv, err := f.ownerConv(ctx)
	if err != nil {
		return err
	}
	const prefix = "subscription-start-set:"
	digest := fmt.Sprintf(":%x", sha256.Sum256([]byte(text)))
	err = f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT message FROM chat_notices WHERE client=? AND channel=? AND substr(message,1,?)=? ORDER BY rowid DESC LIMIT 1`,
			f.Name, conv.Channel, len(prefix), prefix).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if strings.HasSuffix(previous, digest) || (previous == "" && text == "") {
			return nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_notices(client,channel,message,received_at) VALUES(?,?,?,?)`,
			f.Name, conv.Channel, prefix+rand.Text()+digest, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		n, err := res.LastInsertId()
		if err != nil || text == "" {
			return err
		}
		return f.Outbox.WriteTx(ctx, tx, Row{Event: 0, Part: -(1 << 40) - int(n), Conv: conv, Message: surface.Message{Text: text}})
	})
	if err == nil {
		f.Outbox.Wake()
	}
	return err
}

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
