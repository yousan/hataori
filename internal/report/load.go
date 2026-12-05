package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

var ErrInvalidState = errors.New("invalid recorded state event")

var ErrNothing = errors.New("nothing to report: thread is not failed or has no recorded failure")

// Load reads one snapshot, selecting only session metadata and state events.
// It never reads prompts, output, titles, repositories, spec or attachments.
// The returned position identifies the failure privately; it is not in Draft.
func Load(ctx context.Context, db *sql.DB, thread int64, identity func(string) agent.ReportIdentity, issueURL func(string, string) string) (Draft, uint64, error) {
	return load(ctx, db, thread, 0, identity, issueURL)
}

// LoadFailure builds the draft for an exact recorded failure, even when the
// thread has recovered since. It does not read conversation events.
func LoadFailure(ctx context.Context, db *sql.DB, thread int64, position uint64, identity func(string) agent.ReportIdentity, issueURL func(string, string) string) (Draft, uint64, error) {
	if position == 0 {
		return Draft{}, 0, ErrNothing
	}
	return load(ctx, db, thread, position, identity, issueURL)
}

func load(ctx context.Context, db *sql.DB, thread int64, at uint64, identity func(string) agent.ReportIdentity, issueURL func(string, string) string) (Draft, uint64, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Draft{}, 0, err
	}
	defer tx.Rollback()
	var sid int64
	var name, state, sessionState string
	if at == 0 {
		err = tx.QueryRowContext(ctx, `SELECT s.id, s.agent, t.state, s.state FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE t.id=? ORDER BY s.id DESC LIMIT 1`, thread).Scan(&sid, &name, &state, &sessionState)
	} else {
		var raw []byte
		err = tx.QueryRowContext(ctx, `SELECT data FROM events WHERE pos=? AND thread_id=? AND kind='state'`, at, thread).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return Draft{}, 0, ErrNothing
		}
		if err != nil {
			return Draft{}, 0, err
		}
		var event struct {
			Session int64
			To      string
		}
		if json.Unmarshal(raw, &event) != nil {
			return Draft{}, 0, ErrInvalidState
		}
		if event.To != "failed" {
			return Draft{}, 0, ErrNothing
		}
		state, sessionState = "failed", "failed"
		err = tx.QueryRowContext(ctx, `SELECT id,agent FROM sessions WHERE id=? AND thread_id=?`, event.Session, thread).Scan(&sid, &name)
	}

	if errors.Is(err, sql.ErrNoRows) || err == nil && (state != "failed" || sessionState != "failed") {
		return Draft{}, 0, ErrNothing
	}
	if err != nil {
		return Draft{}, 0, err
	}
	// The daemon observes only its local CLI. Prefer the failed session's
	// recorded run over the thread's binding; an unplaced thread is unknown.
	machine, err := reportMachine(ctx, tx, sid, thread)
	if err != nil {
		return Draft{}, 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT pos,time,data FROM events WHERE thread_id=? AND kind='state' AND (?=0 OR pos<=?) ORDER BY pos DESC`, thread, at, at)
	if err != nil {
		return Draft{}, 0, err
	}
	defer rows.Close()
	var failure Failure
	var position uint64
	for rows.Next() {
		var pos uint64
		var ms int64
		var data []byte
		if err := rows.Scan(&pos, &ms, &data); err != nil {
			return Draft{}, 0, err
		}
		var e struct {
			Session int64  `json:"session"`
			From    string `json:"from"`
			To      string `json:"to"`
			Reason  string `json:"reason"`
		}
		// Deliberately exclude detail: it can be a terminal screen containing
		// the conversation. Reason is still untrusted and goes through Scrub.
		if err := json.Unmarshal(data, &e); err != nil {
			return Draft{}, 0, ErrInvalidState
		}
		if e.Session != sid {
			continue
		}
		if position == 0 {
			if e.To != "failed" {
				return Draft{}, 0, ErrNothing
			}
			position = pos
			failure = Failure{From: e.From, Reason: e.Reason, At: time.UnixMilli(ms), Operation: "start"}
			switch {
			case strings.HasPrefix(e.Reason, "resume:"):
				failure.Operation = "resume"
			case e.From == "running":
				failure.Operation = "turn"
			case e.From == "waiting" || e.From == "idle":
				failure.Operation = "input"
			}
			continue
		}
		if failure.Operation == "start" && e.To == "creating" && e.Reason == "wake" {
			failure.Operation = "resume"
		}
		break
	}
	if err := rows.Err(); err != nil {
		return Draft{}, 0, err
	}
	if position == 0 {
		return Draft{}, 0, ErrNothing
	}
	a := agent.ReportIdentity{}
	if identity != nil {
		a = identity(name)
	}
	if !machine.Valid || machine.String != "local" {
		a.Version = ""
	}
	return Build(failure, a, issueURL), position, nil
}

// Offline reports can read pre-placement backups without migrating them.
// Missing historical provenance means unknown, never an assumed local run.
func reportMachine(ctx context.Context, tx *sql.Tx, sid, thread int64) (sql.NullString, error) {
	var hasMachine, hasRuns bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('threads') WHERE name='machine'), EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='session_machine_runs')`).Scan(&hasMachine, &hasRuns)
	if err != nil || !hasMachine {
		return sql.NullString{}, err
	}
	var machine sql.NullString
	if hasRuns {
		err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT machine FROM session_machine_runs WHERE session_id=?), machine) FROM threads WHERE id=?`, sid, thread).Scan(&machine)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT machine FROM threads WHERE id=?`, thread).Scan(&machine)
	}
	return machine, err
}
