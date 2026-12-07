package core

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// pendQuestionAnswer applies and retains an already authorized question answer
// in the caller's transaction. Only a turn created by this answer belongs to
// its delivery failure. An answer joining existing work must not end that work
// when its hook expires, is replaced, or loses delivery authority.
//
// Answer and a Send that answers call it inside their permission, link,
// held-action and pending-authority checks (#1111).
func (c *Core) pendQuestionAnswer(ctx context.Context, tx *store.Tx, sid int64, in session.Input, answer any) (int64, error) {
	if in.Kind != session.Answer || in.Request == "" {
		return 0, fmt.Errorf("core: expected a named question answer: %w", session.ErrRefused)
	}
	var before int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&before); err != nil {
		return 0, fmt.Errorf("core: answer turn ownership: %w", err)
	}
	if err := c.Machine.ApplyTx(ctx, tx, sid, in); err != nil {
		return 0, err
	}
	pending, err := pend(ctx, tx, sid, in.Request, answer, "")
	if err != nil {
		return 0, err
	}
	if before != 0 {
		// ApplyTx kept the existing turn. Refuse an unexpected replacement
		// instead of recording ownership inferred from a different turn.
		res, err := tx.ExecContext(ctx, `UPDATE pending_inputs SET caller_turn = 0 WHERE id = ? AND session_id = ? AND caller_turn = ?`, pending, sid, before)
		if err != nil {
			return 0, fmt.Errorf("core: retain answer turn ownership: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n != 1 {
			return 0, fmt.Errorf("core: answer replaced its existing turn: %w", session.ErrRefused)
		}
	}
	return pending, nil
}

// questionOpen reports whether a thread in state may have an open question
// that input answers: a blocking one while it waits, a non-blocking one
// while it runs or is idle (#1111).
func questionOpen(state control.State) bool {
	return state == control.Waiting || state == control.Running || state == control.Idle
}
