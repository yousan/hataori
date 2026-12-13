package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func (a *api) allowTrustWithdrawal(scope, op string, write bool) error {
	may := control.OpRead
	if write {
		may = control.OpTrust
	}
	if err := a.check(may, op, scope); err != nil {
		return err
	}
	if scope == "" || a.c.People == nil || a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() || a.caller.Via != "dashboard" || a.caller.From != "" || a.caller.Propose || a.caller.NoText || !a.sees(scope) {
		return a.refused(op, scope, "only the scoped owner dashboard may withdraw trusted files")
	}
	if _, ok := a.c.Scopes[scope]; !ok {
		return ErrNotFound
	}
	return nil
}

func (a *api) readTrustWithdrawal(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, scope string, id int64) (control.TrustWithdrawal, error) {
	var out control.TrustWithdrawal
	if id <= 0 {
		return out, control.ErrTrustInvalid
	}
	var at int64
	var by, generation string
	t := &out.Record
	err := q.QueryRowContext(ctx, `SELECT id,scope,repo,file,trusted_by,created_at,generation FROM trusted_files WHERE id=? AND scope=?`, id, scope).Scan(&t.ID, &t.Scope, &t.Repo, &t.File, &by, &at, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if generation == "" {
		return out, fmt.Errorf("core: missing trust record generation")
	}
	t.By = control.Principal(by)
	t.At = time.UnixMilli(at).UTC()
	b, _ := json.Marshal([]any{a.c.People.Owner(), a.c.Scopes[scope].Owner, t.ID, t.Scope, t.Repo, t.File, by, at, generation})
	sum := sha256.Sum256(b)
	out.Version = hex.EncodeToString(sum[:])
	return out, nil
}

func (a *api) TrustWithdrawal(ctx context.Context, scope string, id int64) (control.TrustWithdrawal, error) {
	if err := a.allowTrustWithdrawal(scope, "TrustWithdrawal", false); err != nil {
		return control.TrustWithdrawal{}, err
	}
	return a.readTrustWithdrawal(ctx, a.c.Store.DB, scope, id)
}

func (a *api) WithdrawTrust(ctx context.Context, scope string, id int64, version string, confirmed int64) (control.TrustWithdrawalReceipt, error) {
	var out control.TrustWithdrawalReceipt
	if err := a.allowTrustWithdrawal(scope, "WithdrawTrust", true); err != nil {
		return out, err
	}
	if id <= 0 || confirmed != id {
		return out, control.ErrTrustInvalid
	}
	err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
		current, err := a.readTrustWithdrawal(ctx, tx, scope, id)
		if err != nil {
			return err
		}
		if version == "" || current.Version != version {
			return control.ErrTrustConflict
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM trusted_files WHERE id=? AND scope=?`, id, scope)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return control.ErrTrustConflict
		}
		var remains int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM trusted_files WHERE id=?`, id).Scan(&remains); err != nil {
			return err
		}
		if remains != 0 {
			return control.ErrTrustConflict
		}
		out = control.TrustWithdrawalReceipt{Scope: scope, ID: id, Removed: true}
		return nil
	})
	if err == nil {
		a.c.Log.Info("dashboard trust withdrawn", "scope", scope, "trusted_file", id, "principal", string(a.caller.Principal))
	}
	return out, err
}
