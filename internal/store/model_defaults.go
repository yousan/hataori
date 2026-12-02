package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var ErrModelDefaultConflict = errors.New("model preference changed; read it again")

// ModelDefault stores only the model field. Effort remains owned by its
// preference service. Revision survives clears and binding invalidation.
type ModelDefault struct {
	Scope, Agent, Binding, Model string
	Revision                     int64
	Stale                        bool
}

// ModelDefaultBinding is a complete current scope/agent binding supplied by
// core at configuration activation. A stale row never becomes active merely
// because an old configuration or selected agent returns.
type ModelDefaultBinding struct{ Scope, Agent, Binding string }

type ModelDefaultReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// ReadModelDefault accepts either the database or the current transaction.
// The caller authorizes the target first. Reading never creates a row.
func ReadModelDefault(ctx context.Context, q ModelDefaultReader, scope, agent string) (ModelDefault, error) {
	out := ModelDefault{Scope: scope, Agent: agent}
	err := q.QueryRowContext(ctx, `SELECT binding, model, revision, stale FROM model_defaults WHERE scope = ? AND agent = ?`, scope, agent).
		Scan(&out.Binding, &out.Model, &out.Revision, &out.Stale)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return out, err
}

// WriteModelDefault is storage CAS, not permission or compatibility policy.
// Core checks those in this transaction, composes any effort change in it,
// and writes the receipt before committing. An empty Model is a tombstone.
func (tx *Tx) WriteModelDefault(ctx context.Context, next ModelDefault, expected int64) (ModelDefault, error) {
	if next.Scope == "" || next.Agent == "" || next.Binding == "" || expected < 0 {
		return ModelDefault{}, fmt.Errorf("store: invalid model preference binding or revision")
	}
	var result sql.Result
	var err error
	if expected == 0 {
		result, err = tx.ExecContext(ctx, `INSERT INTO model_defaults (scope, agent, binding, model, revision, stale)
			VALUES (?, ?, ?, ?, 1, 0) ON CONFLICT (scope, agent) DO NOTHING`, next.Scope, next.Agent, next.Binding, next.Model)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE model_defaults SET binding = ?, model = ?, revision = revision + 1, stale = 0
			WHERE scope = ? AND agent = ? AND revision = ?`, next.Binding, next.Model, next.Scope, next.Agent, expected)
	}
	if err != nil {
		return ModelDefault{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return ModelDefault{}, err
	}
	if n != 1 {
		return ModelDefault{}, ErrModelDefaultConflict
	}
	return ReadModelDefault(ctx, tx, next.Scope, next.Agent)
}

// InvalidateModelDefaults observes a complete configuration, not one editor's
// visible scopes. It runs at configuration activation, never on a view GET.
// Keep the old value for authorized stale readback, but retire its revision.
func (tx *Tx) InvalidateModelDefaults(ctx context.Context, current []ModelDefaultBinding) error {
	bindings := make(map[[2]string]string, len(current))
	for _, b := range current {
		key := [2]string{b.Scope, b.Agent}
		if b.Scope == "" || b.Agent == "" || b.Binding == "" || bindings[key] != "" {
			return fmt.Errorf("store: invalid or duplicate model preference binding")
		}
		bindings[key] = b.Binding
	}
	rows, err := tx.QueryContext(ctx, `SELECT scope, agent, binding FROM model_defaults WHERE stale = 0`)
	if err != nil {
		return err
	}
	var stale [][2]string
	for rows.Next() {
		var scope, agent, binding string
		if err := rows.Scan(&scope, &agent, &binding); err != nil {
			rows.Close()
			return err
		}
		key := [2]string{scope, agent}
		if bindings[key] != binding {
			stale = append(stale, key)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, key := range stale {
		if _, err := tx.ExecContext(ctx, `UPDATE model_defaults SET stale = 1, revision = revision + 1 WHERE scope = ? AND agent = ? AND stale = 0`, key[0], key[1]); err != nil {
			return err
		}
	}
	return nil
}

// ModelDefaultReceipt is committed with both preference fields. Fingerprint
// covers the full request (including expected version); Binding prevents an
// old receipt being disclosed under a reassigned target. Core reauthorizes
// every replay before reading it. Data is exact readback, not a new read.
type ModelDefaultReceipt struct {
	Scope, Agent, Principal, Key string
	Binding, Fingerprint         string
	Data                         []byte
}

func ReadModelDefaultReceipt(ctx context.Context, q ModelDefaultReader, scope, agent, principal, key string) (ModelDefaultReceipt, error) {
	out := ModelDefaultReceipt{Scope: scope, Agent: agent, Principal: principal, Key: key}
	err := q.QueryRowContext(ctx, `SELECT binding, fingerprint, data FROM model_default_receipts
		WHERE scope = ? AND agent = ? AND principal = ? AND key = ?`, scope, agent, principal, key).
		Scan(&out.Binding, &out.Fingerprint, &out.Data)
	return out, err
}

func (tx *Tx) WriteModelDefaultReceipt(ctx context.Context, r ModelDefaultReceipt) error {
	if r.Scope == "" || r.Agent == "" || r.Principal == "" || r.Key == "" || r.Binding == "" || r.Fingerprint == "" || len(r.Data) == 0 {
		return fmt.Errorf("store: incomplete model preference receipt")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO model_default_receipts (scope, agent, principal, key, binding, fingerprint, data)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (scope, agent, principal, key) DO NOTHING`,
		r.Scope, r.Agent, r.Principal, r.Key, r.Binding, r.Fingerprint, r.Data)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrModelDefaultConflict
	}
	return nil
}

var modelDefaultsMigration = Migration{Name: "model_defaults", Up: execAll(
	`CREATE TABLE model_defaults (
		scope TEXT NOT NULL,
		agent TEXT NOT NULL,
		binding TEXT NOT NULL,
		model TEXT NOT NULL,
		revision INTEGER NOT NULL CHECK (revision > 0),
		stale INTEGER NOT NULL CHECK (stale IN (0, 1)),
		PRIMARY KEY (scope, agent)
	)`,
	`CREATE TABLE model_default_receipts (
		scope TEXT NOT NULL,
		agent TEXT NOT NULL,
		principal TEXT NOT NULL,
		key TEXT NOT NULL,
		binding TEXT NOT NULL,
		fingerprint TEXT NOT NULL,
		data BLOB NOT NULL,
		PRIMARY KEY (scope, agent, principal, key)
	)`,
)}
