package chat

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// PostThread returns the hataori thread of the post ref, when this front
// end posted it: the thread of the event that its sent rows in ref's
// channel and chat thread show. It is known post provenance, read from what
// was sent, never from the post's text or the chat thread it is in.
//
// Only post rows count. An edit, a delete or a lamp records the message it
// acted on, and a lamp may be on a message that someone else wrote.
//
// It returns false, with no error, when that is not known: ref has no ID;
// no post row of this client is sent as ref (one in any other state, such
// as pending, dropped or cancelled, or another client's, does not count);
// the event shown has no thread; or the rows sent as ref show events of
// different threads, or of a thread and of none.
func (o *Outbox) PostThread(ctx context.Context, ref surface.MessageRef) (control.ThreadID, bool, error) {
	if ref.ID == "" {
		return 0, false, nil
	}
	rows, err := o.Store.DB.QueryContext(ctx, `SELECT DISTINCT e.thread_id FROM chat_outbox o
		LEFT JOIN events e ON e.pos = o.event
		WHERE o.client = ? AND o.channel = ? AND o.thread = ? AND o.ref = ? AND o.state = 'sent'
			AND coalesce(CASE WHEN json_valid(o.message) THEN json_extract(o.message, '$.op') ELSE 'invalid' END, '') = ''
		LIMIT 2`,
		o.Client, ref.Conv.Channel, ref.Conv.Thread, ref.ID)
	if err != nil {
		return 0, false, fmt.Errorf("chat: outbox: post thread: %w", err)
	}
	defer rows.Close()
	var threads []sql.NullInt64
	for rows.Next() {
		var t sql.NullInt64
		if err := rows.Scan(&t); err != nil {
			return 0, false, fmt.Errorf("chat: outbox: post thread: %w", err)
		}
		threads = append(threads, t)
	}
	if err := rows.Err(); err != nil {
		return 0, false, fmt.Errorf("chat: outbox: post thread: %w", err)
	}
	if len(threads) != 1 || !threads[0].Valid {
		return 0, false, nil
	}
	return control.ThreadID(threads[0].Int64), true, nil
}
