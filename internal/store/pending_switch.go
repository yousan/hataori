package store

import (
	"context"
	"database/sql"
	"errors"
)

// pendingSwitchMigration keeps the agent switch asked for while a thread's
// turn runs, to be applied at its next idle boundary (#2161). The primary key
// keeps at most one per thread.
var pendingSwitchMigration = Migration{Name: "pending_agent_switches", Up: execAll(
	`CREATE TABLE pending_agent_switches (
		thread_id INTEGER PRIMARY KEY REFERENCES threads (id),
		agent     TEXT NOT NULL, -- registered adapter name
		model     TEXT NOT NULL DEFAULT '', -- '' for the agent's default
		effort    TEXT NOT NULL DEFAULT '', -- '' for the agent's default
		asked_by  TEXT NOT NULL -- the principal who asked for it
	)`,
)}

// PendingSwitch is an agent switch a thread waits to apply.
type PendingSwitch struct {
	Agent, Model, Effort string
	AskedBy              string
}

// ErrPendingSwitchInvalid is returned for a switch without an agent or
// without who asked.
var ErrPendingSwitchInvalid = errors.New("store: pending switch needs an agent and who asked")

// PutPendingSwitch records p as the thread's pending switch, replacing any
// earlier one.
func (s *Store) PutPendingSwitch(ctx context.Context, thread int64, p PendingSwitch) error {
	if p.Agent == "" || p.AskedBy == "" {
		return ErrPendingSwitchInvalid
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO pending_agent_switches (thread_id, agent, model, effort, asked_by) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (thread_id) DO UPDATE SET agent = excluded.agent, model = excluded.model, effort = excluded.effort, asked_by = excluded.asked_by`,
		thread, p.Agent, p.Model, p.Effort, p.AskedBy)
	return err
}

// PendingSwitch returns the thread's pending switch; ok is false when it
// has none.
func (s *Store) PendingSwitch(ctx context.Context, thread int64) (p PendingSwitch, ok bool, err error) {
	return scanPendingSwitch(s.DB.QueryRowContext(ctx, `SELECT agent, model, effort, asked_by FROM pending_agent_switches WHERE thread_id = ?`, thread))
}

// CancelPendingSwitch removes the thread's pending switch. Cancelling when
// there is none is not an error.
func (s *Store) CancelPendingSwitch(ctx context.Context, thread int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM pending_agent_switches WHERE thread_id = ?`, thread)
	return err
}

// TakePendingSwitch returns the thread's pending switch and removes it in
// one transaction, so that only one taker gets it; ok is false when there
// is none.
func (s *Store) TakePendingSwitch(ctx context.Context, thread int64) (p PendingSwitch, ok bool, err error) {
	err = s.Update(ctx, func(tx *Tx) error {
		p, ok, err = tx.TakePendingSwitch(ctx, thread)
		return err
	})
	return p, ok, err
}

// TakePendingSwitch is Store.TakePendingSwitch inside tx, for a caller that
// applies the switch in the same transaction.
func (tx *Tx) TakePendingSwitch(ctx context.Context, thread int64) (PendingSwitch, bool, error) {
	return scanPendingSwitch(tx.QueryRowContext(ctx, `DELETE FROM pending_agent_switches WHERE thread_id = ? RETURNING agent, model, effort, asked_by`, thread))
}

func scanPendingSwitch(row *sql.Row) (PendingSwitch, bool, error) {
	var p PendingSwitch
	err := row.Scan(&p.Agent, &p.Model, &p.Effort, &p.AskedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return PendingSwitch{}, false, nil
	}
	if err != nil {
		return PendingSwitch{}, false, err
	}
	return p, true, nil
}
