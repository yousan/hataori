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

// supervisorHeldResetMigration keeps, per scope, the position in the event
// log as of the last message held in a supervisor's thread during a usage
// limit stop. Such a message writes no event, and its supervisor_held row is
// deleted once a wake gave it, so the loop guard reads its reset here.
var supervisorHeldResetMigration = Migration{Name: "supervisor_held_resets", Up: execAll(
	`CREATE TABLE supervisor_held_resets (
		scope TEXT PRIMARY KEY,
		pos   INTEGER NOT NULL -- the last event's position when the message was held
	)`,
)}

// A later own-thread held message may apply to different workers after a home
// transfer. Keep every write boundary so replay cannot erase an earlier reset.
// The prior latest boundary is copied without changing any pending message.
var supervisorHeldResetHistoryMigration = Migration{Name: "supervisor_held_resets history", Up: execAll(
	`CREATE TABLE supervisor_held_resets_next (
  scope TEXT NOT NULL,
  pos INTEGER NOT NULL,
  PRIMARY KEY (scope, pos)
 )`,
	`INSERT INTO supervisor_held_resets_next(scope,pos) SELECT scope,pos FROM supervisor_held_resets`,
	`DROP TABLE supervisor_held_resets`,
	`ALTER TABLE supervisor_held_resets_next RENAME TO supervisor_held_resets`,
)}

// A message held in a conversation resets the workers whose home that
// conversation is, so each boundary names the thread the message was held
// in (#3013). Two threads may hold at the same position, so the thread is
// part of the key. A boundary kept before this names thread 0: it was held
// in the supervisor's own thread, which the loop guard resolves when it reads.
var supervisorHeldResetThreadMigration = Migration{Name: "supervisor_held_resets thread", Up: execAll(
	`CREATE TABLE supervisor_held_resets_next (
  scope TEXT NOT NULL,
  pos INTEGER NOT NULL,
  thread INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (scope, pos, thread)
 )`,
	`INSERT INTO supervisor_held_resets_next(scope,pos,thread) SELECT scope,pos,0 FROM supervisor_held_resets`,
	`DROP TABLE supervisor_held_resets`,
	`ALTER TABLE supervisor_held_resets_next RENAME TO supervisor_held_resets`,
)}
