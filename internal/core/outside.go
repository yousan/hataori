package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// outsideProposal is read for each call, rather than when a long-lived
// connection is bound. Approved proposals have no ProposeOutside policy:
// the person's decision authorizes exactly that stored call.
func (a *api) outsideProposal(ctx context.Context) (bool, error) {
	if a.caller.Propose {
		return true, nil
	}
	if !a.caller.ProposeOutside {
		return false, nil
	}
	marks, err := store.BoundMarks(ctx, a.c.Store.DB, a.caller.AsksIn, a.caller.ConversationKey)
	return len(marks) != 0, err
}

var errOutsideChanged = errors.New("the conversation became marked while the call was checked")

func (a *api) outsideCheck(ctx context.Context, tx *store.Tx) error {
	if !a.caller.ProposeOutside {
		return nil
	}
	marks, err := store.BoundMarks(ctx, tx, a.caller.AsksIn, a.caller.ConversationKey)
	if err != nil {
		return err
	}
	if len(marks) != 0 {
		return errOutsideChanged
	}
	return nil
}

// inputMark commits provenance with input acceptance, including input
// before an agent's first conversation ID and a tool read during a turn.
func inputMark(ctx context.Context, tx *store.Tx, id control.ThreadID, sid int64, sources []control.OutsideText) (string, error) {
	var key string
	if err := tx.QueryRowContext(ctx, `SELECT outside_key FROM sessions WHERE id = ?`, sid).Scan(&key); err != nil {
		return "", err
	}
	if err := store.MarkConversation(ctx, tx, id, key, sources); err != nil {
		return "", err
	}
	marks, err := store.ConversationMarks(ctx, tx, id, key)
	if err != nil || len(marks) == 0 {
		return "", err
	}
	return store.OutsideLine(marks) + "\n", nil
}

func (a *api) requestMarks(ctx context.Context, tx *store.Tx, id control.ThreadID, data map[string]any) error {
	if id == 0 {
		return nil
	}
	marks, err := store.BoundMarks(ctx, tx, id, a.caller.ConversationKey)
	if len(marks) != 0 {
		data["outside"] = marks
	}
	return err
}

// proposalMarks reads the marks stored with proposal number of thread
// asksIn when it was made: its proposal_made event's outside. An approved
// call gives them to the worker as its input's provenance, so the person's
// press carries the proposing conversation's mark to the worker (design
// section 7.1, Text by others). Marks are read from what was stored, not
// from the proposing conversation now: a later mark there was not what the
// person approved, and none is ever removed.
func proposalMarks(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, asksIn control.ThreadID, number int64) ([]control.OutsideText, error) {
	var raw sql.NullString
	err := q.QueryRowContext(ctx, `SELECT json_extract(data, '$.outside') FROM events
		WHERE thread_id = ? AND kind = 'proposal_made' AND json_extract(data, '$.number') = ? ORDER BY pos LIMIT 1`, int64(asksIn), number).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !raw.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("core: proposal %d marks: %w", number, err)
	}
	var marks []control.OutsideText
	if err := json.Unmarshal([]byte(raw.String), &marks); err != nil {
		return nil, fmt.Errorf("core: proposal %d marks: %w", number, err)
	}
	return marks, nil
}

func (a *api) markSummary(ctx context.Context, t *control.ThreadInfo) error {
	var err error
	if t.Outside, err = store.CurrentMarks(ctx, a.c.Store.DB, t.ID); err != nil {
		return err
	}
	// The title is the first line of the first input, which went into the
	// thread's own conversation. Its mark may have grown since; that only
	// withholds more.
	if t.TitleOutside, err = store.ConversationMarks(ctx, a.c.Store.DB, t.ID, ""); err != nil {
		return err
	}
	var raw string
	err = a.c.Store.DB.QueryRowContext(ctx, `SELECT u.outside FROM turns u JOIN sessions s ON s.id = u.session_id
		WHERE s.thread_id = ? ORDER BY u.id DESC LIMIT 1`, int64(t.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), &t.LastOutside)
}

// lastProducer is the text event that Last was taken from: the session in
// its data, and its time.
type lastProducer struct {
	Session int64
	At      int64
}

// lastTextMarks is the mark of the turn that wrote Last: of the text
// event's session, the last turn started by the event's time. Turns and
// their events take the session machine's one clock. When no such turn is
// found, such as for an event from before sessions were named in it, every
// mark of the thread's conversations stands in for it.
func (c *Core) lastTextMarks(ctx context.Context, id control.ThreadID, p lastProducer) ([]control.OutsideText, error) {
	var raw string
	err := c.Store.DB.QueryRowContext(ctx, `SELECT u.outside FROM turns u JOIN sessions s ON s.id = u.session_id
		WHERE u.session_id = ? AND s.thread_id = ? AND u.started_at <= ? ORDER BY u.id DESC LIMIT 1`, p.Session, int64(id), p.At).Scan(&raw)
	if err == nil {
		var marks []control.OutsideText
		return marks, json.Unmarshal([]byte(raw), &marks)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT DISTINCT source FROM conversation_marks WHERE thread_id = ? ORDER BY source`, int64(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var marks []control.OutsideText
	for rows.Next() {
		var source string
		var mark control.OutsideText
		if err := rows.Scan(&source); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(source), &mark); err != nil {
			return nil, err
		}
		marks = append(marks, mark)
	}
	return marks, rows.Err()
}
