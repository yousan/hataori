package store

var conversationLimits = Migration{Name: "dashboard conversation limits", Up: execAll(
	`CREATE TABLE dashboard_conversation_limits (
 scope TEXT PRIMARY KEY,
 binding TEXT NOT NULL,
 cap INTEGER NOT NULL CHECK(cap BETWEEN 1 AND 64),
 revision INTEGER NOT NULL CHECK(revision > 0)
 )`,
)}
