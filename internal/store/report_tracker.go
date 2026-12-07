package store

// Choices and attempts survive restarts. An interrupted summary or send stays
// claimed; recovery only redraws its notice and never repeats the side effect.
var reportTrackerMigration = Migration{Name: "report_tracker", Up: execAll(
	`ALTER TABLE report_offers ADD COLUMN report_revision INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE report_offers ADD COLUMN report_shown_revision INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE report_sharing (owner TEXT NOT NULL, destination TEXT NOT NULL, after_offer INTEGER NOT NULL, generation INTEGER NOT NULL, PRIMARY KEY(owner,destination))`,
	`CREATE TABLE report_sends (
 offer INTEGER PRIMARY KEY REFERENCES report_offers(id), destination TEXT NOT NULL,
 state TEXT NOT NULL, automatic INTEGER NOT NULL DEFAULT 0,
 payload TEXT NOT NULL DEFAULT '', reserved_at INTEGER
 )`,
	`CREATE INDEX report_send_rate ON report_sends(reserved_at)`,
)}

// Old consent has no verifiable grantor: retain its record but never activate
// it. A fresh authenticated Always choice replaces it with provenance.
var reportConsentMigration = Migration{Name: "report_consent_provenance", Up: execAll(
	`ALTER TABLE report_sharing ADD COLUMN owner_provenance TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE report_sharing ADD COLUMN grantor TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE report_sharing ADD COLUMN revoked INTEGER NOT NULL DEFAULT 0`,
)}

// Keep the offered facts independent of later binary/adapter upgrades and
// remember which configuration the private message actually renders.
var reportContextMigration = Migration{Name: "report_tracker_context", Up: execAll(
	`ALTER TABLE report_failures ADD COLUMN draft TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE report_offers ADD COLUMN report_presentation TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE report_sends ADD COLUMN host TEXT NOT NULL DEFAULT ''`,
)}
