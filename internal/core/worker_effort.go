package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func preferenceSum(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (a *api) allowWorkerEffort(scope, op string, write bool) error {
	may := control.OpRead
	if write {
		may = control.OpTrust
	}
	if err := a.check(may, op, scope); err != nil {
		return err
	}
	if scope == "" || a.c.People == nil || a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() ||
		a.caller.Via != "dashboard" || a.caller.From != "" || a.caller.Propose || a.caller.NoText || !a.sees(scope) {
		return a.refused(op, scope, "only the scoped owner dashboard may configure future worker effort")
	}
	if _, ok := a.c.Scopes[scope]; !ok {
		return ErrNotFound
	}
	return nil
}

// The source fingerprint identifies only the configured future-ordinary default.
// It includes removed scopes so observed removals keep a durable tombstone.
func (c *Core) workerEffortBinding(scope string) string {
	sc, exists := c.Scopes[scope]
	agent := cmp.Or(sc.Agent, c.Agent)
	model, configured := c.ModelOf(scope, agent, "", "")
	return preferenceSum([]any{scope, exists, sc.Owner, c.People.Owner(), agent, model, configured})
}

func (c *Core) readWorkerEffort(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, scope string, observed workerEffortSource) (control.WorkerEffort, int64, error) {
	sc := c.Scopes[scope]
	agent := cmp.Or(sc.Agent, c.Agent)
	_, configured := c.ModelOf(scope, agent, "", "")
	out := control.WorkerEffort{Scope: scope, Agent: agent, Configured: configured, Effective: configured}
	var live workerEffortSource
	if err := q.QueryRowContext(ctx, `SELECT source,generation FROM dashboard_worker_effort_sources WHERE scope=?`, scope).Scan(&live.fingerprint, &live.generation); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, 0, control.ErrPreferenceConflict
		}
		if ctx.Err() != nil {
			return out, 0, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return out, 0, err
		}
		return out, 0, errWorkerEffortUnavailable
	}
	if live != observed || live.fingerprint != c.workerEffortBinding(scope) {
		return out, 0, control.ErrPreferenceConflict
	}
	binding := workerEffortValueBinding(live)
	var kept, effort string
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT binding,effort,revision FROM dashboard_worker_effort WHERE scope=?`, scope).Scan(&kept, &effort, &revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, 0, err
	}
	if kept == binding {
		out.Effort = effort
		out.Effective = cmp.Or(effort, configured)
	}
	out.Version = preferenceSum([]any{binding, revision, out.Effort})
	return out, revision, nil
}

// Approved proposals already carry the effort that was shown, including an
// empty inherited value. Do not reinterpret it after a preference change.
func (a *api) workerEffortForStart(ctx context.Context, r control.StartRequest, chosen string, confined bool, inherited string) (string, error) {
	if a.caller.Via == control.ViaProposal {
		return r.Effort, nil
	}
	if confined || r.Effort != "" || chosen != cmp.Or(a.c.Scopes[r.Scope].Agent, a.c.Agent) {
		return inherited, nil
	}
	// Legacy in-process embedders can run configured defaults without enabling
	// this optional feature. They cannot read/save preferences or acquire source
	// authority through Start. Failed or superseded observers still refuse.
	a.c.workerEffortSources.mu.Lock()
	initialized, failed := a.c.workerEffortSources.initialized, a.c.workerEffortSources.failed
	_, known := a.c.workerEffortSources.sources[r.Scope]
	a.c.workerEffortSources.mu.Unlock()
	if !initialized || (!known && !failed) {
		return inherited, nil
	}
	source, err := a.c.workerEffortSource(ctx, r.Scope)
	if err != nil {
		return inherited, err
	}
	var preference control.WorkerEffort
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		preference, _, err = a.c.readWorkerEffort(ctx, tx, r.Scope, source)
		return err
	})
	a.c.workerEffortReadError(err)
	return preference.Effective, err
}

func (a *api) WorkerEffort(ctx context.Context, scope string) (control.WorkerEffort, error) {
	if err := a.allowWorkerEffort(scope, "WorkerEffort", false); err != nil {
		return control.WorkerEffort{}, err
	}
	source, err := a.c.workerEffortSource(ctx, scope)
	if err != nil {
		return control.WorkerEffort{}, err
	}
	var out control.WorkerEffort
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		out, _, err = a.c.readWorkerEffort(ctx, tx, scope, source)
		return err
	})
	a.c.workerEffortReadError(err)
	return out, err
}

func (a *api) SetWorkerEffort(ctx context.Context, scope, version, effort string) (control.WorkerEffort, error) {
	if err := a.allowWorkerEffort(scope, "SetWorkerEffort", true); err != nil {
		return control.WorkerEffort{}, err
	}
	source, err := a.c.workerEffortSource(ctx, scope)
	if err != nil {
		return control.WorkerEffort{}, err
	}
	if effort != "" && !slices.Contains(control.Efforts, effort) {
		return control.WorkerEffort{}, control.ErrPreferenceInvalid
	}
	var out control.WorkerEffort
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		current, revision, err := a.c.readWorkerEffort(ctx, tx, scope, source)
		if err != nil {
			return err
		}
		if version == "" || current.Version != version {
			return control.ErrPreferenceConflict
		}
		binding := workerEffortValueBinding(source)
		if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_worker_effort(scope,binding,effort,revision) VALUES(?,?,?,?)
			ON CONFLICT(scope) DO UPDATE SET binding=excluded.binding,effort=excluded.effort,revision=excluded.revision`, scope, binding, effort, revision+1); err != nil {
			return err
		}
		out, _, err = a.c.readWorkerEffort(ctx, tx, scope, source)
		return err
	})
	a.c.workerEffortReadError(err)
	return out, err
}
