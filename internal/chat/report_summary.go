package chat

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

const reportSummaryToken = "report-summary:"

func (f *FrontEnd) pressReportSummary(s surface.Selection, token string) {
	if f.ReportTracker != nil || f.ReportDraft == nil || f.ReportSummary == nil || !f.owner(s.Author) {
		return
	}
	a, b, ok := strings.Cut(token, ":")
	id, e1 := strconv.ParseInt(a, 10, 64)
	pos, e2 := strconv.ParseUint(b, 10, 64)
	if !ok || e1 != nil || e2 != nil || id <= 0 || pos == 0 {
		return
	}
	ctx := f.context()
	var thread int64
	var claimed bool
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		var delivered uint64
		// Bind a press to the current owner's exact delivered message, not
		// merely an owner identity or a guessed offer identifier.
		err := tx.QueryRowContext(ctx, `SELECT delivered_pos FROM report_offers WHERE id=? AND client=? AND owner=? AND recipient=? AND dm_channel=? AND dm_thread=? AND dm_ref=? AND dm_ref<>''`, id, f.Name, f.People.Owner(), s.Author.ID, s.Ref.Conv.Channel, s.Ref.Conv.Thread, s.Ref.ID).Scan(&delivered)
		if err != nil {
			return err
		}
		if delivered != pos {
			return nil
		}
		if err := tx.QueryRowContext(ctx, `SELECT e.thread_id FROM events e JOIN report_failures f ON f.pos=e.pos WHERE e.pos=? AND f.offer=? AND e.kind='state'`, pos, id).Scan(&thread); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO report_summary_requests(offer,pos) VALUES(?,?)`, id, pos)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		claimed = n == 1
		return err
	})
	if err != nil || !claimed {
		return
	}
	text := f.reportText()
	if text.err != nil {
		f.Log.Warn("report summary language unavailable", "err", text.err)
		return
	}
	// The durable claim precedes any agent call. Replayed clicks, a restart,
	// or an ambiguous result never spend quota again automatically.
	d, err := f.ReportSummary(ctx, thread, pos)
	m := surface.Message{Text: text.render("report.summary_failure")}
	if err != nil {
		f.Log.Warn("requested report summary failed", "err", err)
	} else {
		m = surface.Message{Text: text.render("report.summary_success", "thread", fmt.Sprintf("#%d", thread), "draft", text.draft(d)), Links: []surface.Link{{Label: text.render("report.review_draft"), URL: d.URL}}}
		// No summary choice remains, so the fallback offers none.
		m.AttachmentText = text.attachmentReview(false)
	}
	if text.err != nil || !f.owner(s.Author) || ctx.Err() != nil {
		return
	}
	// One reply attempt only; no automatic retry or another agent turn.
	if _, err := f.Driver.Post(ctx, s.Ref.Conv, fmt.Sprintf("report-summary.%d.%d", id, pos), m); err != nil {
		f.Log.Warn("requested report summary delivery failed", "err", err)
	}
}
