package store

// Notices belong to a scope, not to the conversation that will receive
// them. Receipts remain after delivery so a chat redelivery cannot queue
// the same message again. Delivery settlement is added with the turn
// context integration; accepting or fetching a notice never settles it.
var supervisorNoticesMigration = Migration{Name: "supervisor notices", Up: execAll(
	`CREATE TABLE supervisor_notices (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		scope       TEXT NOT NULL,
		client      TEXT NOT NULL,
		channel     TEXT NOT NULL,
		chat_thread TEXT NOT NULL,
		message     TEXT NOT NULL,
		thread_id   INTEGER NOT NULL REFERENCES threads (id),
		person      TEXT NOT NULL,
		received_at INTEGER NOT NULL,
		text        TEXT NOT NULL,
		truncated   INTEGER NOT NULL,
		given       INTEGER NOT NULL DEFAULT 0,
		UNIQUE (scope, client, channel, chat_thread, message)
	)`,
	`CREATE INDEX supervisor_notices_pending ON supervisor_notices (scope, given, id)`,
)}
