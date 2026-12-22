package store

// turnHeadsMigration keeps what a worker's workspace HEAD was at the start
// and at the end of a turn the scope's supervisor started (#1739), so that a
// restart compares the same observations. One row is one read, the first
// one kept: side is 'before' or 'after'. workspace identifies the workspace
// that was read; a replaced workspace has another. state is 'known',
// 'unknown', 'missing' or 'failed'; head is set only when known, and reason
// says why it is not. pos is the position of the turn's event the read was
// taken for.
var turnHeadsMigration = Migration{Name: "turn_heads", Up: execAll(
	`CREATE TABLE turn_heads (
		session_id INTEGER NOT NULL,
		turn       INTEGER NOT NULL,
		side       TEXT NOT NULL CHECK (side IN ('before', 'after')),
		scope      TEXT NOT NULL,
		thread_id  INTEGER NOT NULL,
		workspace  TEXT NOT NULL,
		state      TEXT NOT NULL CHECK (state IN ('known', 'unknown', 'missing', 'failed')),
		head       TEXT NOT NULL DEFAULT '',
		reason     TEXT NOT NULL DEFAULT '',
		pos        INTEGER NOT NULL,
		at         INTEGER NOT NULL, -- unix milliseconds
		PRIMARY KEY (session_id, turn, side),
		CHECK ((state = 'known') = (head != ''))
	)`,
	`CREATE INDEX turn_heads_scope ON turn_heads (scope, pos)`,
)}
