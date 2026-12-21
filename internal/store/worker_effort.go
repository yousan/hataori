package store

var workerEffortMigration = Migration{Name: "dashboard ordinary worker effort", Up: execAll(
	`CREATE TABLE dashboard_worker_effort (
		scope TEXT PRIMARY KEY,
		binding TEXT NOT NULL,
		effort TEXT NOT NULL,
		revision INTEGER NOT NULL
	)`,
)}

var workerEffortSourcesMigration = Migration{Name: "dashboard ordinary worker effort sources", Up: execAll(
	`CREATE TABLE dashboard_worker_effort_sources (scope TEXT PRIMARY KEY, source TEXT NOT NULL, generation TEXT NOT NULL)`,
)}
