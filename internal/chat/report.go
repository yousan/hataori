package chat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// reportEvent records one failure across all front ends. The first eligible
// front end owns delivery; later failures update its notice, including when
// their thread is linked through another front end.
func (f *FrontEnd) reportEvent(ctx context.Context, e control.Event) error {
	if f.ReportDraft == nil || e.Kind != "state" {
		return nil
	}
	var state struct{ To string }
	if err := json.Unmarshal(e.Data, &state); err != nil {
		return err
	}
	if state.To != "failed" {
		return nil
	}
	convs, err := f.linkedConvs(ctx, e.Thread, " AND l.output_after < "+strconv.FormatUint(e.Pos, 10))
	if err != nil || len(convs) == 0 {
		return err
	}
	ids := f.People.IDs(f.People.Owner(), f.Name)
	if len(ids) == 0 {
		return nil
	}
	d, pos, err := f.ReportDraft(ctx, int64(e.Thread), e.Pos)
	if errors.Is(err, report.ErrNothing) || errors.Is(err, report.ErrInvalidState) {
		return nil
	}
	if err != nil {
		return err
	}
	if pos != e.Pos {
		return nil
	}
	thread := fmt.Sprintf("#%d", e.Thread)
	if l, ok := f.Driver.(surface.Linker); ok {
		thread += " " + l.Link(convs[0])
	}
	// Only scrubbed draft fields enter the grouping key. The private thread
	// number and link never enter the draft or issue URL.
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(d.Reason+"\x00"+d.Version+"\x00"+d.Adapter)))
	now := f.now().UnixMilli()
	return f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		var seen int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM report_failures WHERE pos=?`, pos).Scan(&seen)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var id int64
		var count int
		var previous reportNotice
		groups, err := tx.QueryContext(ctx, `SELECT id,count,client,recipient,message FROM report_offers WHERE owner=? AND fingerprint=? AND stopped=0 AND (attempted=0 OR dm_ref<>'') AND opened_at>? AND opened_at<=? ORDER BY id`, f.People.Owner(), key, now-int64(24*time.Hour/time.Millisecond), now)
		if err != nil {
			return err
		}
		for groups.Next() {
			var candidate int64
			var n int
			var client, recipient, message string
			if err = groups.Scan(&candidate, &n, &client, &recipient, &message); err != nil {
				break
			}
			active := client == f.Name || f.Drivers != nil && f.Drivers(client) != nil
			if active && slices.Contains(f.People.IDs(f.People.Owner(), client), recipient) {
				if err = json.Unmarshal([]byte(message), &previous); err != nil {
					break
				}
				id, count = candidate, n
				break
			}
		}
		if err == nil {
			err = groups.Err()
		}
		groups.Close()
		if err != nil {
			return err
		}
		count++
		notice := reportNotice{Position: e.Pos, Thread: thread, Count: count, Draft: d}
		if previous.Position > e.Pos {
			notice = previous
			notice.Count = count
		}
		b, err := json.Marshal(notice)
		if err != nil {
			return err
		}
		if id == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO report_offers(owner,client,recipient,fingerprint,opened_at,count,message) VALUES(?,?,?,?,?,?,?)`, f.People.Owner(), f.Name, ids[0], key, now, count, string(b))
			if err != nil {
				return err
			}
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE report_offers SET count=?,message=? WHERE id=?`, count, string(b), id); err != nil {
				return err
			}
		}
		facts, err := json.Marshal(d)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO report_failures(pos,offer,draft) VALUES(?,?,?)`, pos, id, string(facts))
		return err
	})
}

type reportNotice struct {
	Position uint64
	Thread   string
	Count    int
	Draft    report.Draft
}

func (n reportNotice) message(text *reportText) surface.Message {
	return surface.Message{Text: text.render("report.offer", "count", strconv.Itoa(n.Count), "thread", n.Thread, "draft", text.draft(n.Draft)), Links: []surface.Link{{Label: text.render("report.review_draft"), URL: n.Draft.URL}}}
}

type reportOffer struct {
	id        int64
	count     int
	revision  int
	retries   int
	attempted bool
	recipient string
	notice    reportNotice
	ref       surface.MessageRef
}

func (f *FrontEnd) runReportOffers(ctx context.Context) {
	if f.ReportDraft == nil {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if err := f.flushReportOffers(ctx); err != nil && ctx.Err() == nil {
			f.Log.Warn("report offer delivery incomplete", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (f *FrontEnd) flushReportOffers(ctx context.Context) error {
	if err := f.expireReportConsent(ctx); err != nil {
		return err
	}
	if f.ReportDraft == nil {
		return nil
	}
	if err := f.refreshReportPresentation(ctx); err != nil {
		return err
	}
	ids := f.People.IDs(f.People.Owner(), f.Name)
	if len(ids) == 0 {
		return nil
	}
	rows, err := f.Outbox.Store.DB.QueryContext(ctx, `SELECT id,count,attempted,recipient,message,dm_channel,dm_thread,dm_ref,retries,report_revision FROM report_offers WHERE client=? AND owner=? AND stopped=0 AND retry_at<=? AND (shown<count OR report_shown_revision<report_revision) AND (attempted=0 OR dm_ref<>'') ORDER BY id`, f.Name, f.People.Owner(), f.now().UnixMilli())
	if err != nil {
		return err
	}
	var offers []reportOffer
	for rows.Next() {
		var o reportOffer
		var b string
		if err = rows.Scan(&o.id, &o.count, &o.attempted, &o.recipient, &b, &o.ref.Conv.Channel, &o.ref.Conv.Thread, &o.ref.ID, &o.retries, &o.revision); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(b), &o.notice); err != nil {
			break
		}
		if slices.Contains(ids, o.recipient) {
			offers = append(offers, o)
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	var failures []error
	for _, o := range offers {
		if err := f.deliverReportOffer(ctx, o); err != nil {
			failures = append(failures, f.reportDeliveryFailed(ctx, o, err))
		}
	}
	if err := f.automaticReports(ctx); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (f *FrontEnd) deliverReportOffer(ctx context.Context, o reportOffer) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	text := f.reportText()
	m := o.notice.message(text)
	var handled bool
	if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM report_sends WHERE offer=?)`, o.id).Scan(&handled); err != nil {
		return err
	}
	if f.ReportTracker != nil || handled {
		var err error
		m, err = f.trackerMessage(ctx, o)
		if err != nil {
			return err
		}
	} else if f.ReportSummary != nil {
		m.Text += text.render("report.summary_offer")
		m.Choices = []surface.Choice{{Label: text.render("report.request_summary"), Token: fmt.Sprintf("%s%d:%d", reportSummaryToken, o.id, o.notice.Position)}}
	}
	if f.ReportTracker == nil && !handled && text.language == "ja" {
		m.AttachmentText = text.attachmentReview(f.ReportSummary != nil)
	}
	if text.err != nil {
		return text.err
	}
	var err error
	if o.ref.ID == "" {
		// Opening a private conversation creates no message. Refuse before
		// claiming delivery if the configured recipient cannot be reached.
		conv, err := f.Driver.OpenDirect(ctx, o.recipient)
		if err != nil {
			return err
		}
		res, err := f.Outbox.Store.DB.ExecContext(ctx, `UPDATE report_offers SET attempted=1 WHERE id=? AND attempted=0`, o.id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		o.ref, err = f.Driver.Post(ctx, conv, "report."+strconv.FormatInt(o.id, 10), m)
		if err != nil {
			return err
		}
	} else {
		err = f.Driver.Edit(ctx, o.ref, m)
		if err != nil {
			return err
		}
	}
	// Finish the receipt even when cancellation follows successful delivery.
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	_, err = f.Outbox.Store.DB.ExecContext(save, `UPDATE report_offers SET report_shown_revision=?,shown=?,delivered_pos=?,dm_channel=?,dm_thread=?,dm_ref=?,retries=0,retry_at=0 WHERE id=?`, o.revision, o.count, o.notice.Position, o.ref.Conv.Channel, o.ref.Conv.Thread, o.ref.ID, o.id)
	return err
}

// Permanent refusals are never polled again. Retryable opens/edits back off
// durably; an uncertain POST remains attempted and cannot be reposted.
func (f *FrontEnd) reportDeliveryFailed(ctx context.Context, o reportOffer, cause error) error {
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	stopped := errors.Is(cause, surface.ErrRefused) || errors.Is(cause, surface.ErrGone) || errors.Is(cause, surface.ErrOtherIdentity)
	delay := min(time.Hour, 5*time.Second*time.Duration(1<<min(o.retries, 10)))
	_, err := f.Outbox.Store.DB.ExecContext(save, `UPDATE report_offers SET stopped=?,retry_at=?,retries=retries+1 WHERE id=?`, stopped, f.now().Add(delay).UnixMilli(), o.id)
	return errors.Join(cause, err)
}
