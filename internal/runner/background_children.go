package runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/agent"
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
	pos, listed, found, err := turnEndSubagents(ctx, tx, thread, sessionID, turn, count)
	if err != nil || !found {
		return count, err
	}
	// Even an empty snapshot can be followed by a known child's reactivation.
	// Only missing turn evidence prevents anchoring these later events.
	running, err := subagentsAfter(ctx, tx, thread, sessionID, pos, listed)
	if err != nil {
		return count, err
	}
	return count - len(listed) + len(running), nil
}

// carriedBackground returns the background tasks, and the subagents among
// them, that a turn the runner ends itself carries, such as one whose queued
// input or answer it refuses before the agent got it: the agent never saw
// that turn, so the tasks of session sid's newest ended turn in its current
// agent process still run (#2264). It counts them as background does: that
// turn's count and subagents, corrected by the subagent ends and starts
// reported since, unless the session's agent reports each end in a turn of
// its own. Evidence that does not add up carries that turn's count alone.
func (r *Runner) carriedBackground(ctx context.Context, tx *store.Tx, sid int64) (int, []string, error) {
	var thread, turn int64
	var n int
	var name string
	err := tx.QueryRowContext(ctx, `SELECT s.thread_id, s.agent, t.id, t.background FROM turns t
		JOIN sessions s ON s.id = t.session_id WHERE t.session_id = ? AND t.id > s.agent_after_turn
		AND t.ended_at IS NOT NULL ORDER BY t.id DESC LIMIT 1`, sid).Scan(&thread, &name, &turn, &n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	pos, listed, found, err := turnEndSubagents(ctx, tx, thread, sid, turn, n)
	if err != nil || !found {
		return n, nil, nil
	}
	if agent.ReportsBackgroundEnds(r.Adapters[name]) {
		return n, listed, nil
	}
	running, err := subagentsAfter(ctx, tx, thread, sid, pos, listed)
	if err != nil {
		return 0, nil, err
	}
	return n - len(listed) + len(running), running, nil
}

// turnEndSubagents reads the subagents that the end of session sid's turn
// listed, which ended with count background tasks, and the position of that
// end in thread. found is false without such an end; an end whose list does
// not fit its count is an error.
func turnEndSubagents(ctx context.Context, tx *store.Tx, thread, sid, turn int64, count int) (pos int64, listed []string, found bool, err error) {
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT pos,data FROM events WHERE thread_id=? AND kind='turn_ended' AND json_extract(data,'$.session')=? AND json_extract(data,'$.turn')=? ORDER BY pos DESC LIMIT 1`, thread, sid, turn).Scan(&pos, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	var end struct {
		Background int      `json:"background"`
		Subagents  []string `json:"subagents"`
	}
	if err = json.Unmarshal(raw, &end); err != nil {
		return 0, nil, false, err
	}
	if end.Background != count || len(end.Subagents) > count {
		return 0, nil, false, fmt.Errorf("background: inconsistent turn evidence")
	}
	seen := make(map[string]bool, len(end.Subagents))
	for _, id := range end.Subagents {
		if id == "" || seen[id] {
			return 0, nil, false, fmt.Errorf("background: invalid child identity")
		}
		seen[id] = true
	}
	return pos, end.Subagents, true, nil
}

// subagentsAfter replays the subagent starts and ends that session sid
// reported in thread after event pos onto listed, the subagents a turn's end
// listed as running, and returns those still running by their last report:
// first those of listed, then those started since, in the order of their
// first report.
func subagentsAfter(ctx context.Context, tx *store.Tx, thread, sid, pos int64, listed []string) ([]string, error) {
	active := make(map[string]bool, len(listed))
	for _, id := range listed {
		active[id] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT kind,data FROM events WHERE thread_id=? AND pos>? AND kind IN ('subagent_started','subagent_ended') AND json_extract(data,'$.session')=? ORDER BY pos`, thread, pos, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	later := map[string]bool{}
	var order []string
	for rows.Next() {
		var kind string
		var data []byte
		if err := rows.Scan(&kind, &data); err != nil {
			return nil, err
		}
		var child struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(data, &child); err != nil {
			return nil, err
		}
		if _, known := active[child.ID]; known {
			active[child.ID] = kind == "subagent_started"
		} else if child.ID != "" {
			if _, seen := later[child.ID]; !seen {
				order = append(order, child.ID)
			}
			later[child.ID] = kind == "subagent_started"
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var running []string
	for _, id := range listed {
		if active[id] {
			running = append(running, id)
		}
	}
	for _, id := range order {
		if later[id] {
			running = append(running, id)
		}
	}
	return running, nil
}
