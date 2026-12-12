package store

// A row ID and even all visible values may be reused after withdrawal. Keep
// an independent generation for exact-record compare/delete, including old CLI
// insertions and future field updates, without changing the public record.
var trustGeneration = Migration{Name: "trusted file generations", Up: execAll(
	`ALTER TABLE trusted_files ADD COLUMN generation TEXT NOT NULL DEFAULT ''`,
	`UPDATE trusted_files SET generation=lower(hex(randomblob(16)))`,
	`CREATE TRIGGER trusted_files_generation_insert AFTER INSERT ON trusted_files BEGIN
 UPDATE trusted_files SET generation=lower(hex(randomblob(16))) WHERE id=NEW.id;
 END`,
	`CREATE TRIGGER trusted_files_generation_update AFTER UPDATE OF scope,repo,file,trusted_by,created_at ON trusted_files BEGIN
 UPDATE trusted_files SET generation=lower(hex(randomblob(16))) WHERE id=NEW.id;
 END`,
)}
