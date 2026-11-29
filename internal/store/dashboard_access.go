package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrAccessQueueFull = errors.New("dashboard access: pending request capacity reached; request not recorded")
var dashboardAccessMigration = Migration{Name: "pending member dashboard requests", Up: execAll(
	`CREATE TABLE dashboard_access_requests(reference TEXT PRIMARY KEY,instance TEXT NOT NULL REFERENCES dashboard_setup_instance(id),requester TEXT NOT NULL,identity TEXT NOT NULL,scope TEXT NOT NULL,route TEXT NOT NULL,owner TEXT NOT NULL,source_version TEXT NOT NULL,version TEXT NOT NULL,state TEXT NOT NULL CHECK(state IN ('pending','superseded')))`,
	`CREATE TABLE dashboard_access_keys(instance TEXT NOT NULL REFERENCES dashboard_setup_instance(id),identity TEXT NOT NULL,request_key TEXT NOT NULL,reference TEXT NOT NULL REFERENCES dashboard_access_requests(reference),PRIMARY KEY(instance,identity,request_key))`,
	`CREATE TABLE dashboard_access_attempts(id INTEGER PRIMARY KEY,reference TEXT NOT NULL REFERENCES dashboard_access_requests(reference),identity TEXT NOT NULL,owner TEXT NOT NULL,at INTEGER NOT NULL,outcome TEXT NOT NULL CHECK(outcome IN ('sending','delivered','not_delivered','owner_unreachable','delivery_unknown')))`,
	`CREATE INDEX dashboard_access_attempt_owner ON dashboard_access_attempts(owner,at)`,
	`CREATE INDEX dashboard_access_attempt_identity ON dashboard_access_attempts(identity,at)`,
)}

// AccessRequest is a non-bearer intent/version bound to one instance, person,
// distinct surface identity and scope. It contains no config or message body.
type AccessRequest struct {
	Reference, Instance, Requester, Identity, Scope, Route, Owner, SourceVersion, Version, State string
	Key                                                                                          string
	Decision, DecisionBy, AuthorityVersion                                                       string
}

const accessBaseColumns = `reference,instance,requester,identity,scope,route,owner,source_version,version,state`
const accessColumns = accessBaseColumns + `,decision,decision_by,authority_version`

func scanAccess(row interface{ Scan(...any) error }) (p AccessRequest, err error) {
	err = row.Scan(&p.Reference, &p.Instance, &p.Requester, &p.Identity, &p.Scope, &p.Route, &p.Owner, &p.SourceVersion, &p.Version, &p.State, &p.Decision, &p.DecisionBy, &p.AuthorityVersion)
	return
}

func (s *Store) PutAccessRequest(ctx context.Context, p AccessRequest) (out AccessRequest, err error) {
	err = s.Update(ctx, func(tx *Tx) error {
		var e error
		out, e = scanAccess(tx.QueryRowContext(ctx, `SELECT `+accessColumns+` FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND reference=(SELECT reference FROM dashboard_access_keys WHERE instance=(SELECT id FROM dashboard_setup_instance) AND identity=? AND request_key=?)`, p.Identity, p.Key))
		if e == nil {
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		old, e := scanAccess(tx.QueryRowContext(ctx, `SELECT `+accessColumns+` FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND identity=? AND scope=? AND state='pending' AND decision IN ('pending','approved') ORDER BY rowid DESC LIMIT 1`, p.Identity, p.Scope))
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e == nil && old.Requester == p.Requester && old.Route == p.Route && old.Owner == p.Owner && (old.SourceVersion == p.SourceVersion || (old.Decision == "approved" && old.AuthorityVersion == p.AuthorityVersion)) {
			out = old
		} else {
			if _, e = tx.ExecContext(ctx, `UPDATE dashboard_access_requests SET state='superseded' WHERE instance=(SELECT id FROM dashboard_setup_instance) AND identity=? AND scope=? AND state='pending' AND decision IN ('pending','approved')`, p.Identity, p.Scope); e != nil {
				return e
			}
			var identity, total int
			if e = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(identity=?),0) FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND state='pending' AND decision IN ('pending','approved')`, p.Identity).Scan(&total, &identity); e != nil {
				return e
			}
			if identity >= AccessQueuePerIdentity || total >= AccessQueueGlobal {
				return ErrAccessQueueFull
			}
			out, e = scanAccess(tx.QueryRowContext(ctx, `INSERT INTO dashboard_access_requests (`+accessBaseColumns+`) SELECT lower(hex(randomblob(16))),id,?,?,?,?,?,?,lower(hex(randomblob(16))),'pending' FROM dashboard_setup_instance RETURNING `+accessColumns, p.Requester, p.Identity, p.Scope, p.Route, p.Owner, p.SourceVersion))
			if e != nil {
				return e
			}
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO dashboard_access_keys(instance,identity,request_key,reference) VALUES(?,?,?,?)`, out.Instance, p.Identity, p.Key, out.Reference)
		return e
	})
	return
}
func (s *Store) AccessRequest(ctx context.Context, ref string) (AccessRequest, error) {
	return scanAccess(s.DB.QueryRowContext(ctx, `SELECT `+accessColumns+` FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND reference=?`, ref))
}
func (s *Store) LatestAccessRequest(ctx context.Context, requester, identity, scope string) (AccessRequest, error) {
	return scanAccess(s.DB.QueryRowContext(ctx, `SELECT `+accessColumns+` FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND requester=? AND identity=? AND (?='' OR scope=?) ORDER BY rowid DESC LIMIT 1`, requester, identity, scope, scope))
}

type accessQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func accessAttempts(ctx context.Context, q accessQuerier, p AccessRequest, now time.Time) ([]AccessNoticeAttempt, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,reference,identity,owner,at,outcome FROM dashboard_access_attempts WHERE reference=? OR (identity=? AND at>?) OR (owner=? AND at>?) ORDER BY at,id`, p.Reference, p.Identity, now.Add(-AccessRequesterWindow).Unix(), p.Owner, now.Add(-AccessOwnerWindow).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessNoticeAttempt
	for rows.Next() {
		var a AccessNoticeAttempt
		var at int64
		if err := rows.Scan(&a.ID, &a.Reference, &a.Identity, &a.Owner, &at, &a.Outcome); err != nil {
			return nil, err
		}
		a.At = time.Unix(at, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Store) AccessNoticeStatus(ctx context.Context, p AccessRequest, now time.Time) (AccessNoticeDisposition, error) {
	a, e := accessAttempts(ctx, s.DB, p, now)
	if e != nil {
		return AccessNoticeDisposition{}, e
	}
	return AccessNoticePolicy(now, p.Reference, p.Identity, p.Owner, a), nil
}

// ReserveAccessNotice commits admission before a surface can be contacted.
// A crash or an ambiguous post failure leaves explicit uncertainty rather
// than replaying a notice whose delivery cannot be disproved.
func (s *Store) ReserveAccessNotice(ctx context.Context, p AccessRequest, now time.Time) (d AccessNoticeDisposition, attempt AccessNoticeAttempt, err error) {
	err = s.Update(ctx, func(tx *Tx) error {
		var state, version, decision string
		if e := tx.QueryRowContext(ctx, `SELECT state,version,decision FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND reference=?`, p.Reference).Scan(&state, &version, &decision); e != nil {
			return e
		}
		if state != "pending" || decision != "pending" || version != p.Version {
			return errors.New("dashboard access: intent superseded")
		}
		a, e := accessAttempts(ctx, tx, p, now)
		if e != nil {
			return e
		}
		d = AccessNoticePolicy(now, p.Reference, p.Identity, p.Owner, a)
		if !d.Send {
			return nil
		}
		attempt = AccessNoticeAttempt{Reference: p.Reference, Identity: p.Identity, Owner: p.Owner, At: now, Outcome: "sending"}
		return tx.QueryRowContext(ctx, `INSERT INTO dashboard_access_attempts(reference,identity,owner,at,outcome) VALUES(?,?,?,?,'sending') RETURNING id`, p.Reference, p.Identity, p.Owner, now.Unix()).Scan(&attempt.ID)
	})
	return
}
func (s *Store) FinishAccessNotice(ctx context.Context, a AccessNoticeAttempt, outcome string) error {
	switch outcome {
	case "delivered", "not_delivered", "owner_unreachable", "delivery_unknown":
	default:
		return errors.New("dashboard access: invalid delivery outcome")
	}
	return s.Update(ctx, func(tx *Tx) error {
		r, e := tx.ExecContext(ctx, `UPDATE dashboard_access_attempts SET outcome=? WHERE id=? AND reference=? AND outcome='sending'`, outcome, a.ID, a.Reference)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e == nil && n != 1 {
			return errors.New("dashboard access: delivery outcome already recorded")
		}
		return e
	})
}
