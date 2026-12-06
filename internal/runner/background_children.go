package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/store"
)

// remainingBackground subtracts only positively ended children listed by the
// selected latest turn. A child that starts after that turn ended (for example
// one spawned by a listed child) is absent from the list, so it adds one until
// its own end is committed. It reads committed events without rewriting that
// turn's historical outcome/count or starting work. The caller retains its
// process boundary and timeout policy; missing legacy evidence preserves the
// count.
func remainingBackground(ctx context.Context, tx *store.Tx, sessionID int64, count int) (int, error) {
	var thread, turn int64
	if err := tx.QueryRowContext(ctx, `SELECT s.thread_id, t.id FROM sessions s JOIN turns t ON t.session_id=s.id WHERE s.id=? ORDER BY t.id DESC LIMIT 1`, sessionID).Scan(&thread, &turn); err != nil {
		return count, err
	}
	var pos int64
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT pos,data FROM events WHERE thread_id=? AND kind='turn_ended' AND json_extract(data,'$.session')=? AND json_extract(data,'$.turn')=? ORDER BY pos DESC LIMIT 1`, thread, sessionID, turn).Scan(&pos, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return count, nil
	}
	if err != nil {
		return count, err
	}
	var end struct {
		Background int      `json:"background"`
		Subagents  []string `json:"subagents"`
	}
	if err = json.Unmarshal(raw, &end); err != nil {
		return count, err
	}
	if end.Background != count || len(end.Subagents) > count {
		return count, fmt.Errorf("background: inconsistent turn evidence")
	}
	active := make(map[string]bool, len(end.Subagents))
	for _, id := range end.Subagents {
		if _, exists := active[id]; id == "" || exists {
			return count, fmt.Errorf("background: invalid child identity")
		}
		active[id] = true
	}
	// Even an empty snapshot can be followed by a known child's reactivation.
	// Only missing turn evidence prevents anchoring these later events.
	rows, err := tx.QueryContext(ctx, `SELECT kind,data FROM events WHERE thread_id=? AND pos>? AND kind IN ('subagent_started','subagent_ended') AND json_extract(data,'$.session')=? ORDER BY pos`, thread, pos, sessionID)
	if err != nil {
		return count, err
	}
	defer rows.Close()
	later := map[string]bool{}
	for rows.Next() {
		var kind string
		var data []byte
		if err := rows.Scan(&kind, &data); err != nil {
			return count, err
		}
		var child struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(data, &child); err != nil {
			return count, err
		}
		if _, known := active[child.ID]; known {
			active[child.ID] = kind == "subagent_started"
		} else if child.ID != "" {
			later[child.ID] = kind == "subagent_started"
		}
	}
	if err := rows.Err(); err != nil {
		return count, err
	}
	for _, running := range active {
		if !running {
			count--
		}
	}
	for _, running := range later {
		if running {
			count++
		}
	}
	return count, nil
}
