package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// Keep one settled work write as the durable assessment/report association.
// This is the existing file journal, not model-supplied receipt prose. Its
// normal recovery settles an interrupted write before a wake reads the file.
// A byte-identical rewrite keeps the original association, including its final.
func retainWorkWrite(ctx context.Context, tx *store.Tx, id int64) error {
	var keep int64
	err := tx.QueryRowContext(ctx, `SELECT coalesce(min(old.id), ?1) FROM supervisor_writes cur
		LEFT JOIN supervisor_writes old ON old.scope = cur.scope AND old.dir = cur.dir
		AND old.path = cur.path AND old.version = cur.version AND old.done = 1
		WHERE cur.id = ?1`, id).Scan(&keep)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE supervisor_writes SET done = 1 WHERE id = ?`, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM supervisor_writes WHERE done = 1 AND id <> ?1
		AND scope = (SELECT scope FROM supervisor_writes WHERE id = ?2)
		AND dir = (SELECT dir FROM supervisor_writes WHERE id = ?2)
		AND path = (SELECT path FROM supervisor_writes WHERE id = ?2)`, keep, id)
	return err
}

type workWrite struct{ id, thread, pos int64 }

func (j workWrite) marker(version string) string {
	return fmt.Sprintf("\nPending work report %d %s\n", j.id, version)
}

// workReportContext is evaluated only within an already admitted own wake.
// It never schedules, sends, edits the assessment or retries transport. Any
// associated final ends rendering recovery, even if policy suppresses it or
// transport has no known result. That uncertainty must not create a new send.
func (w *Waker) workReportContext(ctx context.Context, dir, version string, r WorkRecord) string {
	unknown := "Work report association unknown; retain the record and wait for explicit reconciliation. Do not render or post another copy.\n"
	var j workWrite
	err := w.Core.Store.DB.QueryRowContext(ctx, `SELECT id, thread, pos FROM supervisor_writes
		WHERE scope = ? AND dir = ? AND path = ? AND version = ? AND done = 1 ORDER BY id LIMIT 1`,
		w.Scope, dir, WorkPath, version).Scan(&j.id, &j.thread, &j.pos)
	if err != nil {
		return unknown
	}
	final, err := w.workReportFinal(ctx, r.ReportThread, j, j.marker(version))
	if err != nil {
		return unknown
	}
	if final == 0 {
		return j.marker(version) + "Assessment complete; its report is pending rendering. Read work_record again. If this association and destination are still current, render the report as the ordinary final answer here, under current reporting and authority limits. Do not repeat the completed work or create another sender/reminder.\n"
	}
	status, err := w.workReportStatus(ctx, r.ReportThread, final)
	if err != nil {
		status = "unknown"
	}
	return fmt.Sprintf("Work report prepared at final event %d; delivery: %s. Do not render or post another copy. Existing reporting policy and transport own any hold/refusal/unknown result; stored assessment is not delivery.\n", final, status)
}

// Locate finals only in the actual open writer turn (if it is the recorded
// own thread), or in a subsequent own wake that received this exact journal
// association. An unrelated person's later answer cannot discharge it.
func (w *Waker) workReportFinal(ctx context.Context, own control.ThreadID, j workWrite, marker string) (uint64, error) {
	db := w.Core.Store.DB
	var kind string
	var data []byte
	matched := false
	var session, turn int64
	var wake bool
	if j.thread == int64(own) {
		err := db.QueryRowContext(ctx, `SELECT kind, data FROM events WHERE scope = ? AND thread_id = ?
			AND pos <= ? AND kind IN ('turn_started', 'turn_ended') ORDER BY pos DESC LIMIT 1`, w.Scope, own, j.pos).Scan(&kind, &data)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		if kind == "turn_started" {
			var d struct{ Session, Turn int64 }
			if err := json.Unmarshal(data, &d); err != nil {
				return 0, err
			}
			session, turn, matched = d.Session, d.Turn, true
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT pos, kind, data FROM events WHERE scope = ? AND thread_id = ?
		AND pos > ? ORDER BY pos LIMIT 1025`, w.Scope, own, j.pos)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
		if n > 1024 {
			return 0, errors.New("work report event window exceeded")
		}
		var pos uint64
		if err := rows.Scan(&pos, &kind, &data); err != nil {
			return 0, err
		}
		var d struct {
			Session, Turn int64
			Key, Text     string
			Final         bool
		}
		if err := json.Unmarshal(data, &d); err != nil {
			return 0, err
		}
		switch kind {
		case "turn_started":
			session, turn, matched = d.Session, d.Turn, false
			_, target, ok := ParseWakeKey(d.Key)
			wake = ok && target == own
		case "input":
			if wake && d.Session == session && d.Turn == turn && strings.Contains(d.Text, marker) {
				matched = true
			}
		case "turn_ended":
			matched, wake = false, false
		case "text":
			if matched && d.Session == session && d.Final {
				return pos, nil
			}
		}
	}
	return 0, rows.Err()
}

// Observe exact ordinary final rows for the authorized thread's current links.
// Prepared includes policy-held/suppressed finals and reader lag. Only all
// observed ordinary rows sent is called sent. No observation causes a retry.
func (w *Waker) workReportStatus(ctx context.Context, own control.ThreadID, final uint64) (string, error) {
	rows, err := w.Core.Store.DB.QueryContext(ctx, `SELECT o.state, o.failures FROM chat_outbox o
		JOIN links l ON l.id = o.link AND l.client = o.client AND l.channel = o.channel AND l.thread = o.thread
		JOIN threads t ON t.id = l.thread_id
		WHERE t.scope = ? AND t.id = ? AND o.event = ? AND o.part = 0 AND o.decoration = 0
		AND coalesce(json_extract(o.message, '$.op'), '') = ''`, w.Scope, own, final)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	count := 0
	var pending, refused, unknown bool
	for rows.Next() {
		var state string
		var failures int
		if err := rows.Scan(&state, &failures); err != nil {
			return "", err
		}
		count++
		switch {
		case state == "sent":
		case state == "dropped" || state == "cancelled":
			refused = true
		case state == "pending" && failures == 0:
			pending = true
		default:
			unknown = true
		}
	}
	status := "sent (observed ordinary rows)"
	switch {
	case count == 0:
		status = "prepared; enqueue not established (policy may hold or suppress)"
	case unknown:
		status = "unknown"
	case refused:
		status = "refused (possibly partial or policy-cancelled)"
	case pending:
		status = "enqueued; delivery unconfirmed"
	}
	return status, rows.Err()
}
