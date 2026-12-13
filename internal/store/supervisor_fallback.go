package store

// Append-only runtime state and notice receipts for the optional fallback.
var supervisorFallbackMigration = Migration{Name: "supervisor fallback selection", Up: execAll(
	`CREATE TABLE supervisor_fallbacks (
		scope TEXT PRIMARY KEY,
		thread INTEGER NOT NULL REFERENCES threads(id),
		state TEXT NOT NULL
	)`,
	`CREATE TABLE supervisor_fallback_notices (
		session INTEGER PRIMARY KEY REFERENCES sessions(id),
		scope TEXT NOT NULL,
		thread INTEGER NOT NULL REFERENCES threads(id),
		agent TEXT NOT NULL,
		told INTEGER NOT NULL DEFAULT 0
	)`,
)}
