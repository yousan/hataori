package store

import "context"

var dashboardDecisionMigration = Migration{Name: "revocable member dashboard decisions", Up: execAll(
	`ALTER TABLE dashboard_access_requests ADD COLUMN decision TEXT NOT NULL DEFAULT 'pending' CHECK(decision IN ('pending','approved','denied','revoked'))`,
	`ALTER TABLE dashboard_access_requests ADD COLUMN decision_by TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE dashboard_access_requests ADD COLUMN authority_version TEXT NOT NULL DEFAULT ''`,
)}

// DecideAccess compares the exact durable intent inside the write transaction.
// The service revalidates the current owner and source before calling it.
func (s *Store) DecideAccess(ctx context.Context, expected AccessRequest, action, owner, authorityVersion string) (out AccessRequest, err error) {
	err = s.Update(ctx, func(tx *Tx) error {
		p, e := scanAccess(tx.QueryRowContext(ctx, `SELECT `+accessColumns+` FROM dashboard_access_requests WHERE instance=(SELECT id FROM dashboard_setup_instance) AND reference=?`, expected.Reference))
		if e != nil {
			return e
		}
		if p.Version != expected.Version || p.SourceVersion != expected.SourceVersion || p.Requester != expected.Requester || p.Identity != expected.Identity || p.Scope != expected.Scope || p.Route != expected.Route || p.Owner != expected.Owner {
			return ErrAccessDecision
		}
		next, changed, e := AccessDecisionTransition(p.State, p.Decision, action)
		if e != nil {
			return e
		}
		if changed {
			if _, e := tx.ExecContext(ctx, `UPDATE dashboard_access_requests SET decision=?,decision_by=?,authority_version=? WHERE reference=?`, next, owner, authorityVersion, p.Reference); e != nil {
				return e
			}
			p.Decision, p.DecisionBy, p.AuthorityVersion = next, owner, authorityVersion
		}
		out = p
		return nil
	})
	return
}

// InvalidateAccessGrant permanently closes an approval observed under removed
// scope/identity/owner/source authorization after the transaction commits.
func (s *Store) InvalidateAccessGrant(ctx context.Context, p AccessRequest) error {
	return s.Update(ctx, func(tx *Tx) error {
		_, e := tx.ExecContext(ctx, `UPDATE dashboard_access_requests SET decision='revoked' WHERE reference=? AND instance=? AND instance=(SELECT id FROM dashboard_setup_instance) AND version=? AND decision='approved'`, p.Reference, p.Instance, p.Version)
		return e
	})
}
