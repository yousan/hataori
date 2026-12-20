package store

var channelNamesMigration = Migration{Name: "dashboard channel names", Up: execAll(
	`CREATE TABLE dashboard_channel_names (
		scope TEXT PRIMARY KEY,
		binding TEXT NOT NULL,
		name TEXT NOT NULL,
		revision INTEGER NOT NULL
	)`,
	`CREATE TABLE dashboard_channel_name_sources (
  scope TEXT PRIMARY KEY,
  source TEXT NOT NULL,
  generation TEXT NOT NULL
 )`,
)}
