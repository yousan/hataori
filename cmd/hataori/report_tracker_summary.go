package main

import (
	"context"
	"database/sql"
	"path/filepath"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/report"
)

// Keep tracker input selection separate from the human-reviewed summary path.
func requestedTrackerSummary(ctx context.Context, root string, cfg *instance.Config, db *sql.DB, thread int64, pos uint64, identity func(string) agent.ReportIdentity) (report.Draft, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return report.Draft{}, err
	}
	return report.SummarizeTracker(ctx, db, thread, pos, identity, reportIssueURL, summaryTurn(abs, cfg))
}
