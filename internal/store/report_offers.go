package store

// Delivery intent is recorded before the remote POST. An ambiguous result
// cannot safely be retried after the service's nonce retention has expired.
var reportOffersMigration = Migration{Name: "report_offers", Up: execAll(
	`CREATE TABLE report_offers (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 owner TEXT NOT NULL, client TEXT NOT NULL, recipient TEXT NOT NULL,
 fingerprint TEXT NOT NULL, opened_at INTEGER NOT NULL,
 count INTEGER NOT NULL, shown INTEGER NOT NULL DEFAULT 0,
 message TEXT NOT NULL, attempted INTEGER NOT NULL DEFAULT 0,
 stopped INTEGER NOT NULL DEFAULT 0, retry_at INTEGER NOT NULL DEFAULT 0, retries INTEGER NOT NULL DEFAULT 0,
 dm_channel TEXT NOT NULL DEFAULT '', dm_thread TEXT NOT NULL DEFAULT '', dm_ref TEXT NOT NULL DEFAULT ''
 )`,
	`CREATE INDEX report_offers_group ON report_offers(owner, fingerprint, opened_at)`,
	`CREATE TABLE report_failures (pos INTEGER PRIMARY KEY, offer INTEGER NOT NULL REFERENCES report_offers(id))`,
)}
