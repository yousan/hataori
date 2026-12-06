package store

import (
	"context"
	"database/sql"
	"errors"
)

var dashboardSetupMigration = Migration{Name: "owner local dashboard setup", Up: execAll(
	`CREATE TABLE dashboard_setup_instance (id TEXT PRIMARY KEY)`,
	`INSERT INTO dashboard_setup_instance(id) VALUES(lower(hex(randomblob(16))))`,
	`CREATE TABLE dashboard_setups (
		reference TEXT PRIMARY KEY,
		instance TEXT NOT NULL REFERENCES dashboard_setup_instance(id),
		requester TEXT NOT NULL,
		identity TEXT NOT NULL,
		request_key TEXT NOT NULL,
		base_version TEXT NOT NULL,
		version TEXT NOT NULL,
		listen TEXT NOT NULL,
		change INTEGER NOT NULL CHECK(change IN (0,1)),
		applied INTEGER NOT NULL DEFAULT 0 CHECK(applied IN (0,1)),
		cancelled INTEGER NOT NULL DEFAULT 0 CHECK(cancelled IN (0,1)),
		UNIQUE(instance, requester, identity, request_key)
	)`,
)}

// DashboardSetup stores only non-bearer identity, intent and content versions.
// In particular it has no credential, source configuration, URL or chat body.
type DashboardSetup struct {
	Reference, Instance, Requester, Identity, Key string
	BaseVersion, Version, Listen                  string
	Change, Applied, Cancelled                    bool
}

const setupColumns = `reference,instance,requester,identity,request_key,base_version,version,listen,change,applied,cancelled`

func scanSetup(row interface{ Scan(...any) error }) (p DashboardSetup, err error) {
	err = row.Scan(&p.Reference, &p.Instance, &p.Requester, &p.Identity, &p.Key, &p.BaseVersion, &p.Version, &p.Listen, &p.Change, &p.Applied, &p.Cancelled)
	return
}

func (s *Store) PutDashboardSetup(ctx context.Context, p DashboardSetup) (DashboardSetup, error) {
	var out DashboardSetup
	err := s.Update(ctx, func(tx *Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO dashboard_setups (`+setupColumns+`) SELECT lower(hex(randomblob(16))),id,?,?,?,?,?,?,?,0,0 FROM dashboard_setup_instance WHERE 1
			ON CONFLICT(instance,requester,identity,request_key) DO NOTHING`, p.Requester, p.Identity, p.Key, p.BaseVersion, p.Version, p.Listen, p.Change)
		if err != nil {
			return err
		}
		out, err = scanSetup(tx.QueryRowContext(ctx, `SELECT `+setupColumns+` FROM dashboard_setups WHERE instance=(SELECT id FROM dashboard_setup_instance) AND requester=? AND identity=? AND request_key=?`, p.Requester, p.Identity, p.Key))
		return err
	})
	return out, err
}

func (s *Store) DashboardSetup(ctx context.Context, reference string) (DashboardSetup, error) {
	return scanSetup(s.DB.QueryRowContext(ctx, `SELECT `+setupColumns+` FROM dashboard_setups WHERE instance=(SELECT id FROM dashboard_setup_instance) AND reference=?`, reference))
}

func (s *Store) LatestDashboardSetup(ctx context.Context, requester, identity string) (DashboardSetup, error) {
	return scanSetup(s.DB.QueryRowContext(ctx, `SELECT `+setupColumns+` FROM dashboard_setups WHERE instance=(SELECT id FROM dashboard_setup_instance) AND requester=? AND (?='' OR identity=?) ORDER BY rowid DESC LIMIT 1`, requester, identity, identity))
}

func (s *Store) AppliedDashboardSetup(ctx context.Context) (DashboardSetup, error) {
	// Cancellation ends continuation; it never silently undoes applied settings.
	return scanSetup(s.DB.QueryRowContext(ctx, `SELECT `+setupColumns+` FROM dashboard_setups WHERE instance=(SELECT id FROM dashboard_setup_instance) AND applied=1 ORDER BY rowid DESC LIMIT 1`))
}

func (s *Store) SetDashboardSetup(ctx context.Context, reference, version string, cancel bool) error {
	return s.Update(ctx, func(tx *Tx) error {
		field := "applied"
		if cancel {
			field = "cancelled"
		}
		// A second service or delayed apply cannot replace a local address
		// already approved against the same source, even across processes.
		guard := ""
		if !cancel {
			guard = ` AND NOT EXISTS (SELECT 1 FROM dashboard_setups AS other WHERE other.instance=dashboard_setups.instance AND other.base_version=dashboard_setups.base_version AND other.applied=1 AND other.listen<>dashboard_setups.listen)`
		}
		r, err := tx.ExecContext(ctx, `UPDATE dashboard_setups SET `+field+`=1 WHERE instance=(SELECT id FROM dashboard_setup_instance) AND reference=? AND version=? AND (cancelled=0 OR ?=1)`+guard, reference, version, cancel)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("dashboard setup: intent changed or cancelled")
		}
		return nil
	})
}

// IsMissingDashboardSetup distinguishes an absent record from a store failure.
func IsMissingDashboardSetup(err error) bool { return errors.Is(err, sql.ErrNoRows) }
