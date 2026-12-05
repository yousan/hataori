package store

// supervisorStopMigration keeps a scope's supervisor from being woken while
// its agent's usage window is used up: supervisor_stops holds the scope's
// last such stop, and supervisor_held the messages people wrote in the
// supervisor's threads during it, which the first wake after it carries.
var supervisorStopMigration = Migration{Name: "supervisor_stops", Up: execAll(
	`CREATE TABLE supervisor_stops (
		scope  TEXT PRIMARY KEY,
		thread INTEGER NOT NULL, -- the supervisor's thread whose turn met the limit
		pos    INTEGER NOT NULL, -- that turn's turn_ended
		until  INTEGER NOT NULL, -- unix milliseconds: no supervisor turn starts before
		known  INTEGER NOT NULL, -- 1 when until is the agent's reported reset time
		active INTEGER NOT NULL  -- 1 until the waker ended the stop
	)`,
	`CREATE TABLE supervisor_held (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		scope     TEXT NOT NULL,
		thread    INTEGER NOT NULL,
		principal TEXT NOT NULL,
		text      TEXT NOT NULL,
		at        INTEGER NOT NULL, -- unix milliseconds
		wake      TEXT, -- the key of the stored wake that carries it; NULL while none does
		stopped   TEXT -- the refused wake key; retained without automatic delivery
	)`,
	`CREATE INDEX supervisor_held_scope ON supervisor_held (scope, id)`,
)}
