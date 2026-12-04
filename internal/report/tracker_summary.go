package report

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/agent"
)

// trackerPresentations is a closed output language whose variable text comes
// exclusively from Build's already-disclosable facts. Agent prose, even after
// human-review scrubbing, is never an input to these sentences. Both orders
// retain the failure, operation and transition; neither invents attempted fixes.
func trackerPresentations(d Draft) (string, string) {
	operation := "Operation: " + d.Operation + ". State: " + d.State + "."
	cause := "Reported cause: " + cut(d.Reason, 350) + "."
	return operation + " " + cause, cause + " " + operation
}

// TrackerSummary validates a presentation, not words found in private context.
// Invalid output has an explicit, fact-dependent fallback; it neither drops the
// summary nor lets untrusted output choose new report facts or claim a remedy.
func TrackerSummary(d Draft, output string) string {
	operation, cause := trackerPresentations(d)
	switch output {
	case operation, cause, "Fact summary (agent prose not accepted): " + operation:
		return output
	default:
		return "Fact summary (agent prose not accepted): " + operation
	}
}

// SummarizeTracker uses the existing confined turn mechanism with draft facts
// only. It does not query conversation events, thread titles, repositories,
// identities, workspace paths or attachments. Agent/scope select local adapter
// settings and are not interpolated into the prompt or event.
func SummarizeTracker(ctx context.Context, db *sql.DB, thread int64, position uint64, identity func(string) agent.ReportIdentity, issueURL func(string, string) string, turn SummaryTurn) (Draft, error) {
	if turn == nil {
		return Draft{}, errors.New("report summary is unavailable")
	}
	d, pos, err := LoadFailure(ctx, db, thread, position, identity, issueURL)
	if err != nil {
		return Draft{}, err
	}
	var name, scope string
	if err = db.QueryRowContext(ctx, `SELECT s.agent,t.scope FROM events e JOIN sessions s ON s.id=json_extract(e.data,'$.session') JOIN threads t ON t.id=s.thread_id WHERE e.pos=? AND e.thread_id=? AND s.thread_id=?`, pos, thread, thread).Scan(&name, &scope); err != nil {
		return Draft{}, err
	}
	operation, cause := trackerPresentations(d)
	prompt := "Choose the clearest factual failure summary. Return exactly operation-first or cause-first, no prose. Only these already-scrubbed report facts are available; do not infer what was tried.\noperation-first: " + operation + "\ncause-first: " + cause
	raw, err := turn(ctx, name, scope, prompt)
	if err != nil {
		return Draft{}, fmt.Errorf("report summary turn failed; no report was submitted: %w", err)
	}
	switch strings.TrimSpace(raw) {
	case "operation-first":
		d.Summary = operation
	case "cause-first":
		d.Summary = cause
	default:
		d.Summary = TrackerSummary(d, raw)
	}
	return d, nil
}
