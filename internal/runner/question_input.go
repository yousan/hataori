package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// typedQuestionCurrent runs with the live codec locked, for immediate answers
// and recovered pending answers. Untyped answers retain their existing behavior.
// A typed answer belongs to its request-opening event, even when an agent reuses
// a request ID. Retiring it must never end a continuing or replacement turn.
func (r *Runner) typedQuestionCurrent(ctx context.Context, sid, pending int64) (bool, error) {
	current := false
	err := r.Store.Update(ctx, func(tx *store.Tx) error {
		var raw, request string
		var held int64
		var thread control.ThreadID
		err := tx.QueryRowContext(ctx, `SELECT p.data,p.request,p.held_action,s.thread_id FROM pending_inputs p JOIN sessions s ON s.id=p.session_id WHERE p.id=? AND p.session_id=?`, pending, sid).Scan(&raw, &request, &held, &thread)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var metadata struct {
			QuestionPosition int64 `json:"question_position"`
		}
		if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
			return err
		}
		if metadata.QuestionPosition == 0 {
			current = true
			return nil
		}
		// Other request handles may coexist. Only a later opening or withdrawal
		// of this handle invalidates its accepted typed answer.
		var matches int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM requests r WHERE r.session_id=? AND r.request=? AND r.state='answered' AND r.approval=0 AND ?>0 AND ?=(SELECT max(e.pos) FROM events e WHERE e.thread_id=? AND e.kind IN ('request','request_withdrawn') AND json_extract(e.data,'$.session')=? AND json_extract(e.data,'$.request')=r.handle)`, sid, request, metadata.QuestionPosition, metadata.QuestionPosition, int64(thread), sid).Scan(&matches); err != nil {
			return err
		}
		if matches == 1 {
			current = true
			return nil
		}
		reason := "the typed reply's original question was replaced or withdrawn before delivery; no replacement question was answered"
		if held != 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE machine_held_actions SET state='refused',reason=? WHERE id=?`, reason, held); err != nil {
				return err
			}
		}
		data, _ := json.Marshal(map[string]any{"action": "answer", "state": "refused", "reason": reason})
		if _, err := tx.Append(ctx, control.Event{Thread: thread, Kind: "machine_action", Time: time.Now(), Data: data}); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM pending_inputs WHERE id=? AND session_id=?`, pending, sid)
		return err
	})
	return current, err
}
