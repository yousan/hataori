package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func limitSum(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (a *api) allowConversationLimit(scope, op string, write bool) error {
	may := control.OpRead
	if write {
		may = control.OpTrust
	}
	if err := a.check(may, op, scope); err != nil {
		return err
	}
	if scope == "" || a.c.People == nil || a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() ||
		a.caller.Via != "dashboard" || a.caller.From != "" || a.caller.Propose || a.caller.NoText || !a.sees(scope) {
		return a.refused(op, scope, "only the scoped owner dashboard may configure conversation limits")
	}
	if _, ok := a.c.Scopes[scope]; !ok {
		return ErrNotFound
	}
	if a.c.Scopes[scope].ConversationsAtOnce <= 0 {
		return control.ErrLimitInvalid
	}
	return nil
}

func (c *Core) readConversationLimit(ctx context.Context, q *store.Tx, scope string) (control.ConversationLimit, int64, error) {
	sc := c.Scopes[scope]
	out := control.ConversationLimit{Scope: scope, Configured: sc.ConversationsAtOnce, Limit: sc.ConversationsAtOnce}
	binding := limitSum([]any{scope, sc.Owner, c.People.Owner(), sc.ConversationsAtOnce})
	var kept string
	var cap int
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT binding,cap,revision FROM dashboard_conversation_limits WHERE scope=?`, scope).Scan(&kept, &cap, &revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, 0, err
	}
	if kept == binding {
		out.Limit = cap
	} else if kept != "" {
		// Retire an observed mismatch permanently, even if source values later
		// return. Preserve the row/revision so an old writer cannot revive it.
		if _, err := q.ExecContext(ctx, `UPDATE dashboard_conversation_limits SET binding='',revision=revision+1 WHERE scope=?`, scope); err != nil {
			return out, 0, err
		}
		revision++
	}
	out.Version = limitSum([]any{binding, revision, out.Limit})
	return out, revision, nil
}

// Only scopes with an existing positive configured cap participate. Reading
// this value neither starts workers nor changes which scopes have supervisors.
func (c *Core) effectiveConversationLimit(ctx context.Context, tx *store.Tx, scope string) (int, error) {
	if c.Scopes[scope].ConversationsAtOnce <= 0 {
		return 0, nil
	}
	out, _, err := c.readConversationLimit(ctx, tx, scope)
	return out.Limit, err
}

func (a *api) ConversationLimit(ctx context.Context, scope string) (control.ConversationLimit, error) {
	if err := a.allowConversationLimit(scope, "ConversationLimit", false); err != nil {
		return control.ConversationLimit{}, err
	}
	var out control.ConversationLimit
	err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		out, _, err = a.c.readConversationLimit(ctx, tx, scope)
		return err
	})
	return out, err
}

// Retire removed scopes and changed sources before recovery can launch work,
// including scopes with no waiting input or dashboard reader this lifetime.
func (c *Core) retireConversationLimits(ctx context.Context) error {
	return c.Store.Update(ctx, func(tx *store.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT scope FROM dashboard_conversation_limits WHERE binding != ''`)
		if err != nil {
			return err
		}
		var scopes []string
		for rows.Next() {
			var scope string
			if err := rows.Scan(&scope); err != nil {
				rows.Close()
				return err
			}
			scopes = append(scopes, scope)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, scope := range scopes {
			if _, _, err := c.readConversationLimit(ctx, tx, scope); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *api) SetConversationLimit(ctx context.Context, scope, version string, cap, confirmed int) (control.ConversationLimit, error) {
	if err := a.allowConversationLimit(scope, "SetConversationLimit", true); err != nil {
		return control.ConversationLimit{}, err
	}
	if cap < 1 || cap > 64 || confirmed != cap {
		return control.ConversationLimit{}, control.ErrLimitInvalid
	}
	var out control.ConversationLimit
	err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
		current, revision, err := a.c.readConversationLimit(ctx, tx, scope)
		if err != nil {
			return err
		}
		if version == "" || current.Version != version {
			return control.ErrLimitConflict
		}
		sc := a.c.Scopes[scope]
		binding := limitSum([]any{scope, sc.Owner, a.c.People.Owner(), sc.ConversationsAtOnce})
		if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_conversation_limits(scope,binding,cap,revision) VALUES(?,?,?,?) ON CONFLICT(scope) DO UPDATE SET binding=excluded.binding,cap=excluded.cap,revision=excluded.revision`, scope, binding, cap, revision+1); err != nil {
			return err
		}
		out, _, err = a.c.readConversationLimit(ctx, tx, scope)
		return err
	})
	if err == nil {
		a.c.places.tell()
	} // An explicit save lets the scheduler reconsider queued input.
	return out, err
}
