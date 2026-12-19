package store

// A claim survives restart and is never automatically retried: an uncertain
// provider call or reply must not spend the owner's quota again.
var reportSummaryMigration = Migration{Name: "report_summary_requests", Up: execAll(
	`ALTER TABLE report_offers ADD COLUMN delivered_pos INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE report_summary_requests (offer INTEGER NOT NULL REFERENCES report_offers(id),pos INTEGER NOT NULL,PRIMARY KEY(offer,pos))`,
)}
