package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// WindowAccount is supplied by daemon configuration and launch identity, never
// a tool request or provider payload. An empty Directory is a valid default
// login; an empty Machine or Agent is not evidence of an account.
type WindowAccount struct {
	Machine, Agent, Directory string
}

// ReadWindowObservations reads only the named account's existing provenance.
// It neither probes a provider nor chooses the most recently reporting account.
// Legacy records without per-window provenance are deliberately unavailable.
func ReadWindowObservations(ctx context.Context, db *sql.DB, account WindowAccount) ([]WindowObservation, error) {
	if account.Machine == "" || account.Agent == "" {
		return nil, fmt.Errorf("missing trusted window account")
	}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT observations FROM agent_limits WHERE machine=? AND agent=? AND config_dir=?`,
		account.Machine, account.Agent, account.Directory).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read window observations: %w", err)
	}
	var out []WindowObservation
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		// Do not include stored data, account paths or JSON snippets in logs.
		return nil, fmt.Errorf("invalid stored window observations")
	}
	return out, nil
}
