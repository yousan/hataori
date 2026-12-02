// Package reportturn runs an explicitly requested report summary in an
// isolated, private instance, using the existing confined adapter/runner path.
package reportturn

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Run never receives the live instance store or failed workspace. The scratch
// state is retained privately: no workspace is removed, overwritten or resumed.
// No MCP capabilities are granted and adapters must honor confinement.
func Run(ctx context.Context, parent string, command host.Command, name string, adapter agent.Adapter, model, effort, prompt string) (text string, result error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	root, err := os.MkdirTemp(parent, "report-summary-")
	if err != nil {
		return "", err
	}
	for _, p := range []string{"state", "work"} {
		if err := os.Mkdir(filepath.Join(root, p), 0700); err != nil {
			return "", err
		}
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		return "", err
	}
	defer st.Close()
	work := filepath.Join(root, "work")
	err = st.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO threads(id,scope,key,title,repo,started_by,state,created_at,updated_at,workspace,kind,confined) VALUES(1,'report','summary','Report summary','','owner','creating',1,1,?,'lookup',1)`, work); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,?,'creating',1,1)`, name)
		return err
	})
	if err != nil {
		return "", err
	}
	m := &session.Machine{Store: st}
	r := &runner.Runner{Store: st, Machine: m, Root: root, Host: command, Adapters: map[string]agent.Adapter{name: adapter}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), StartTimeout: 30 * time.Second,
		Confine: func(context.Context, runner.ConfinedLaunch) (runner.Confined, error) { return runner.Confined{}, nil }}
	// End only the host in this call's fresh private state directory, even
	// when the turn is waiting or timed out (ordinary Shut refuses those).
	defer func() {
		r.Close()
		dir := runner.StateDir(root, 1)
		if _, exists, _ := host.ReadSpec(dir); exists {
			if _, err := host.Stop(dir, time.Second, 2*time.Second); err != nil {
				text = ""
				result = errors.New("report summary could not finish its isolated session")
			}
		}
	}()
	if err := r.Start(ctx, core.Launch{Session: 1, Thread: 1, Agent: name, Dir: work, Model: model, Effort: effort, Principal: "owner", Key: "summary", Input: control.Input{Text: prompt}, Confined: true}); err != nil {
		return "", err
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var state string
		if err := st.DB.QueryRowContext(ctx, `SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil {
			return "", err
		}
		if state == "failed" || state == "waiting" || state == "closed" {
			return "", errors.New("report summary turn did not complete")
		}
		var outcome sql.NullString
		err := st.DB.QueryRowContext(ctx, `SELECT status FROM turns WHERE session_id=1 AND ended_at IS NOT NULL ORDER BY id LIMIT 1`).Scan(&outcome)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if err == nil {
			if !outcome.Valid || outcome.String != "completion" {
				return "", errors.New("report summary turn did not complete")
			}

			var raw []byte
			err := st.DB.QueryRowContext(ctx, `SELECT data FROM events WHERE thread_id=1 AND kind='text' AND json_extract(data,'$.final')=1 ORDER BY pos DESC LIMIT 1`).Scan(&raw)
			if err != nil {
				return "", errors.New("report summary returned no final text")
			}
			var e struct{ Text string }
			if json.Unmarshal(raw, &e) != nil || e.Text == "" {
				return "", errors.New("report summary returned no final text")
			}
			return e.Text, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}
