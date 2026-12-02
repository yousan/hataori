package store

var workerEffortMigration = Migration{Name: "dashboard ordinary worker effort", Up: execAll(
	`CREATE TABLE dashboard_worker_effort (
		scope TEXT PRIMARY KEY,
		binding TEXT NOT NULL,
		effort TEXT NOT NULL,
		revision INTEGER NOT NULL
	)`,
)}
