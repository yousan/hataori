package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// The binding prevents a stored label from transferring to a different
// configured client, configured name or instance owner while that source is
// current. Return protection depends on successfully recorded source history.
func (c *Core) channelNameBinding(scope string) string {
	_, exists := c.Scopes[scope]
	b, _ := json.Marshal([]any{scope, exists, c.Scopes[scope].Owner, c.Scopes[scope].Name, c.People.Owner()})
	return channelNameSum(string(b))
}

func channelNameSum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (a *api) allowChannelName(scope, op string, write bool) error {
	may := control.OpRead
	if write {
		may = control.OpTrust
	}
	if err := a.check(may, op, scope); err != nil {
		return err
	}
	// Reuse the owner's dashboard action permission without granting surface
	// naming or host setup privileges to browser callers, agents or plugins.
	if !a.channelNameOwner(scope) {
		return a.refused(op, scope, "only the scoped owner dashboard may configure its display name")
	}
	if _, ok := a.c.Scopes[scope]; !ok {
		return ErrNotFound
	}
	return nil
}

func (a *api) channelNameOwner(scope string) bool {
	return scope != "" && a.c.People != nil && a.caller.Principal != "" &&
		string(a.caller.Principal) == a.c.People.Owner() && a.caller.Via == "dashboard" &&
		a.caller.From == "" && !a.caller.NoText && !a.caller.Propose && a.sees(scope)
}

// ChannelDisplayName is an optional projection, not an explicit setting read.
// Skip ineligible callers before invoking the audited setting operation. The
// admitted read still performs all its ordinary checks and source validation.
func (a *api) ChannelDisplayName(ctx context.Context, scope string) (string, error) {
	if !a.channelNameOwner(scope) || !a.caller.May.Has(control.OpRead) ||
		(a.caller.Limit != nil && !slices.Contains(a.caller.Limit.Operations, "ChannelName")) {
		return "", nil
	}
	setting, err := a.ChannelName(ctx, scope)
	return setting.Name, err
}

func (c *Core) readChannelName(ctx context.Context, q *store.Tx, scope string, observed channelNameSource) (control.ChannelName, int64, error) {
	out := control.ChannelName{Scope: scope, Configured: c.Scopes[scope].Name}
	var live channelNameSource
	err := q.QueryRowContext(ctx, `SELECT source,generation FROM dashboard_channel_name_sources WHERE scope=?`, scope).Scan(&live.fingerprint, &live.generation)
	if errors.Is(err, sql.ErrNoRows) {
		return out, 0, control.ErrSettingConflict
	}
	if err != nil {
		if ctx.Err() != nil {
			return out, 0, ctx.Err()
		}
		return out, 0, errChannelNamesUnavailable
	}
	if live != observed || live.fingerprint != c.channelNameBinding(scope) {
		return out, 0, control.ErrSettingConflict
	}
	valueBinding := channelNameValueBinding(live)
	var binding, name string
	var revision int64
	err = q.QueryRowContext(ctx, `SELECT binding, name, revision FROM dashboard_channel_names WHERE scope=?`, scope).Scan(&binding, &name, &revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, 0, err
	}
	if binding == valueBinding {
		out.Name = name
	}
	b, _ := json.Marshal([]any{valueBinding, revision, out.Name})
	out.Version = channelNameSum(string(b))
	return out, revision, nil
}

func (a *api) ChannelName(ctx context.Context, scope string) (control.ChannelName, error) {
	if err := a.allowChannelName(scope, "ChannelName", false); err != nil {
		return control.ChannelName{}, err
	}
	source, err := a.c.channelNameSource(ctx, scope)
	if err != nil {
		return control.ChannelName{}, err
	}
	var out control.ChannelName
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		out, _, err = a.c.readChannelName(ctx, tx, scope, source)
		return err
	})
	a.c.channelNameReadError(err)
	return out, err
}

func (a *api) SetChannelName(ctx context.Context, scope, version, name string) (control.ChannelName, error) {
	if err := a.allowChannelName(scope, "SetChannelName", true); err != nil {
		return control.ChannelName{}, err
	}
	source, err := a.c.channelNameSource(ctx, scope)
	if err != nil {
		return control.ChannelName{}, err
	}
	if !utf8.ValidString(name) || len(name) > MaxName || strings.TrimSpace(name) != name || strings.ContainsFunc(name, unicode.IsControl) {
		return control.ChannelName{}, control.ErrSettingInvalid
	}
	var out control.ChannelName
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		current, revision, err := a.c.readChannelName(ctx, tx, scope, source)
		if err != nil {
			return err
		}
		if version == "" || current.Version != version {
			return control.ErrSettingConflict
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_channel_names(scope,binding,name,revision) VALUES(?,?,?,?)
			ON CONFLICT(scope) DO UPDATE SET binding=excluded.binding,name=excluded.name,revision=excluded.revision`, scope, channelNameValueBinding(source), name, revision+1); err != nil {
			return err
		}
		out, _, err = a.c.readChannelName(ctx, tx, scope, source)
		return err
	})
	a.c.channelNameReadError(err)
	return out, err
}
