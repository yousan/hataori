package store

var versionOutagesMigration = Migration{Name: "agent_version_outages", Up: execAll(
	`CREATE TABLE agent_version_outages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		agent TEXT NOT NULL,
		installed TEXT NOT NULL,
		verified TEXT NOT NULL,
		closed INTEGER NOT NULL DEFAULT 0,
		told INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE UNIQUE INDEX agent_version_outage_open ON agent_version_outages (agent, installed, verified) WHERE closed = 0`,
)}
