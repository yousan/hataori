package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// FreshSelection is a daemon client's choice for an accepted fresh input.
// Selected commits the client's selection with the input and its session.
type FreshSelection struct {
	Agent, Model, Effort string
	// StopPos binds any stopped-input exception to the exact active stop.
	StopPos  uint64
	Selected func(int64) error
}

func (c *Core) selectFreshTx(ctx context.Context, tx *store.Tx, thread control.ThreadID, sid int64, in FirstInput, choice *FreshSelection) (*Launch, error) {
	var old string
	if err := tx.QueryRowContext(ctx, `SELECT agent FROM sessions WHERE id=?`, sid).Scan(&old); err != nil {
		return nil, err
	}
	if choice.Agent == old {
		return nil, choice.Selected(sid)
	}
	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM pending_placements WHERE thread_id=?) +
		(SELECT count(*) FROM pending_inputs WHERE session_id=?) +
		(SELECT count(*) FROM waiting_inputs WHERE thread_id=?) +
		(SELECT count(*) FROM requests WHERE session_id=? AND state='open')`,
		int64(thread), sid, int64(thread), sid).Scan(&pending); err != nil {
		return nil, err
	}
	if pending != 0 {
		return nil, ErrBusy
	}
	var dir string
	if err := tx.QueryRowContext(ctx, `SELECT workspace FROM threads WHERE id=? AND confined=1 AND machine='local'`, int64(thread)).Scan(&dir); err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, fmt.Errorf("core: fresh selection has no working directory")
	}
	var err error
	if earlier, ok := c.Runner.(EarlierRunner); ok {
		in.Context, err = earlier.Earlier(ctx, tx, thread)
		if err != nil {
			return nil, err
		}
	}
	owed, err := owedAtWake(ctx, tx, sid)
	if err != nil {
		return nil, err
	}
	in.Context = owed + in.Context
	// The selected agent's first conversation is not set aside: it becomes
	// the session's resumable conversation and carries the earlier context.
	// So the wake's outside sources (#1909) mark the thread's conversation
	// key, with the input, before the agent reads either.
	if err := store.MarkConversation(ctx, tx, thread, "", in.Outside); err != nil {
		return nil, err
	}
	marks, err := store.ConversationMarks(ctx, tx, thread, "")
	if err != nil {
		return nil, err
	}
	if len(marks) != 0 {
		in.Context = store.OutsideLine(marks) + "\n" + in.Context
	}
	in.ConversationKey = ""
	in.Dir, in.PreviousSession, in.AcceptedOperation = dir, sid, control.OpSend
	in.Wake = false
	// Closing and replacing are atomic. Shut only drains the already closed
	// old identity after commit; recovery must do that before the new launch.
	if err := c.Machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.Close, Reason: "fresh selection"}); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	now := c.now().UnixMilli()
	res, err := tx.ExecContext(ctx, `INSERT INTO sessions (thread_id,agent,state,model,effort,first_input,launch,created_at,updated_at,outside_key)
		VALUES (?,?,'creating',?,?,?,1,?,?,'')`, int64(thread), choice.Agent, choice.Model, choice.Effort, string(raw), now, now)
	if err != nil {
		return nil, err
	}
	next, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	next, err = c.newAttachmentSession(ctx, tx, next)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE threads SET state='creating',updated_at=? WHERE id=?`, now, int64(thread)); err != nil {
		return nil, err
	}
	if err := choice.Selected(next); err != nil {
		return nil, err
	}
	return &Launch{Session: next, Thread: thread, Agent: choice.Agent, Model: choice.Model, Effort: choice.Effort,
		Dir: dir, Principal: in.Principal, Key: in.Key, Confined: true}, nil
}

// RecoverFresh retries only the new session already committed for this
// accepted fresh key. It creates no selection and carries the original
// input authority through recoverSession, just as daemon startup does.
func (c *Core) RecoverFresh(ctx context.Context, scope, key string) error {
	var sid int64
	var thread control.ThreadID
	err := c.Store.DB.QueryRowContext(ctx, `SELECT s.id,s.thread_id FROM inbox i
		JOIN sessions s ON s.id=json_extract(CAST(i.data AS TEXT),'$.session')
		JOIN threads t ON t.id=s.thread_id
		WHERE i.key=? AND json_extract(CAST(i.data AS TEXT),'$.thread')=t.id
		AND t.scope=? AND t.confined=1 AND s.state='creating' AND s.launch IN (1,2)
		AND json_valid(s.first_input) AND json_extract(s.first_input,'$.previous_session')>0
		AND json_extract(s.first_input,'$.key')=?`, sendInboxKey(scope, key, nil), scope, key).Scan(&sid, &thread)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.recoverSession(ctx, sid, thread)
}
