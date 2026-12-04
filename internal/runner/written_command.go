package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// markWrittenActions commits correlation and the written marker together,
// before contacting the holder. A crash must never expose a new written
// marker with a previous attempt's command identity.
func (r *Runner) markWrittenActions(lv *live, a agent.Actions) error {
	return r.Store.Update(context.Background(), func(tx *store.Tx) error {
		return r.setWrittenTx(context.Background(), tx, lv, a.Inputs, true, a.InputText, a.InputCommands)
	})
}

// writtenInputs preflights the entire set before a codec can consume any of it.
func (r *Runner) writtenInputs(lv *live) ([]agent.Input, error) {
	var fi string
	if err := r.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=?`, lv.id).Scan(&fi); err != nil {
		return nil, err
	}
	var ins []agent.Input
	if fi != "" {
		var f firstInput
		if err := json.Unmarshal([]byte(fi), &f); err != nil {
			return nil, err
		}
		if f.Sent && f.Written {
			ins = append(ins, agent.Input{ID: firstInputID, Text: f.Context + f.Input().ForAgent(), Written: true, WrittenAt: time.UnixMilli(f.WrittenAt), WrittenText: f.WrittenText, Command: f.WrittenCommand, Earlier: !f.Current})
		}
	}
	rows, err := r.Store.DB.Query(`SELECT id,data,context,written,written_text,written_at,written_command FROM pending_inputs WHERE session_id=? AND request='' AND written!=0 ORDER BY id`, lv.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, written, at int64
		var data, earlier string
		var text, command *string
		if err := rows.Scan(&id, &data, &earlier, &written, &text, &at, &command); err != nil {
			return nil, err
		}
		var in control.Input
		if err := json.Unmarshal([]byte(data), &in); err != nil {
			return nil, err
		}
		var parts [][]byte
		if command != nil {
			if err := json.Unmarshal([]byte(*command), &parts); err != nil {
				return nil, fmt.Errorf("invalid written command for input %d: %w", id, err)
			}
			if len(parts) == 0 {
				return nil, fmt.Errorf("empty written command for input %d", id)
			}
		}
		ins = append(ins, agent.Input{ID: strconv.FormatInt(id, 10), Text: earlier + in.Text, Written: true, WrittenAt: time.UnixMilli(at), WrittenText: text, Command: parts, Earlier: written != writtenNow})
	}
	return ins, rows.Err()
}

func (r *Runner) writtenRecoveryFailed(lv *live, err error) {
	lv.warmPending = true
	r.pauseIO(lv, err)
}
