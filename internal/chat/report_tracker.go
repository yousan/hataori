package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

const reportSendToken = "report-send:"

type reportSend struct {
	state, payload, destination, host string
	automatic                         bool
}

func (f *FrontEnd) trackerMessage(ctx context.Context, o reportOffer) (surface.Message, error) {
	var send reportSend
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT state,payload,destination,automatic,host FROM report_sends WHERE offer=?`, o.id).Scan(&send.state, &send.payload, &send.destination, &send.automatic, &send.host)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return surface.Message{}, err
	}
	text := f.reportText()
	notice := text.render("tracker.disabled")
	var sharing, afterOffer int64
	if f.ReportTracker != nil {
		notice = text.render("tracker.destination", "host", f.ReportTracker.Host())
		sharing, afterOffer, err = f.reportConsent(ctx, f.Outbox.Store.DB)
		if err != nil {
			return surface.Message{}, err
		}
		if send.host == "" && send.destination == f.ReportTracker.Identity() {
			send.host = f.ReportTracker.Host()
		}
	}
	if send.host == "" {
		send.host = text.render("tracker.previous_destination")
	}
	if f.ReportPrivacyNote != "" {
		notice += text.render("reportdisplay.privacy_note", "note", f.ReportPrivacyNote)
	}
	brief := text.render("tracker.available_brief", "count", strconv.Itoa(o.count))
	m := surface.Message{Text: notice + text.render("tracker.available", "count", strconv.Itoa(o.count), "thread", o.notice.Thread)}
	var choicePosition uint64
	token := func(action string) string {
		return fmt.Sprintf("%s%s:%d:%s:%d", reportSendToken, action, o.id, f.ReportTracker.Identity()[:32], choicePosition)
	}
	if send.state == "" {
		d, position, err := f.trackerPreviewDraft(ctx, o)
		if err != nil {
			return surface.Message{}, err
		}
		choicePosition = position
		m.Text += text.render("tracker.first_failure", "draft", text.draft(d))
		m.Choices = []surface.Choice{{Label: text.render("tracker.send_once"), Token: token("once")}, {Label: text.render("tracker.send_always"), Token: token("always")}, {Label: text.render("tracker.send_no"), Token: token("no")}}
		if sharing > 0 && o.id > afterOffer {
			m.Choices = nil
			brief = text.render("tracker.automatic_pending")
			m.Text += "\n" + brief
		}
	} else {
		status := ""
		if send.state == "sent" {
			key := "tracker.status.sent"
			if send.automatic {
				key = "tracker.status.sent_automatically"
			}
			status = text.render(key, "host", send.host)
		} else {
			switch send.state {
			case "summarizing", "sending", "no", "limited", "summary_failed", "unconfirmed", "stopped", "owner_changed":
				status = text.render("tracker.status." + send.state)
			}
			status += text.render("tracker.attempt_destination", "host", send.host)
		}
		brief = status
		m.Text += status
		if send.payload != "" {
			m.Text += text.render("tracker.exact_event", "event", send.payload)
		}
	}
	if sharing > 0 {
		m.Choices = append(m.Choices, surface.Choice{Label: text.render("tracker.stop_automatic"), Token: fmt.Sprintf("%sstop:%d:%s:%d", reportSendToken, o.id, f.ReportTracker.Identity()[:32], sharing)})
	}
	// Keep the destination/quota notice visible even if the full report needs an attachment.
	m.AttachmentNotice = notice + "\n" + brief
	if text.language == "ja" {
		m.AttachmentText = m.AttachmentNotice + text.render("reportdisplay.download")
	}
	return m, text.err
}

func (f *FrontEnd) pressReportSend(s surface.Selection, token string) {
	if f.ReportTracker == nil || f.ReportDraft == nil || f.ReportSummary == nil || !f.owner(s.Author) {
		return
	}
	action, raw, ok := strings.Cut(token, ":")
	parts := strings.Split(raw, ":")
	if len(parts) != 3 || parts[1] != f.ReportTracker.Identity()[:32] {
		return
	}
	consent, consentErr := strconv.ParseInt(parts[2], 10, 64)
	if consentErr != nil || consent < 0 {
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if !ok || err != nil || id <= 0 || (action != "once" && action != "always" && action != "no" && action != "stop") {
		return
	}
	var bound int
	ctx := f.context()
	err = f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT 1 FROM report_offers WHERE id=? AND owner=? AND client=? AND recipient=? AND dm_channel=? AND dm_thread=? AND dm_ref=? AND dm_ref<>''`, id, f.People.Owner(), f.Name, s.Author.ID, s.Ref.Conv.Channel, s.Ref.Conv.Thread, s.Ref.ID).Scan(&bound)
	if err != nil {
		return
	}
	if err := f.chooseReportSend(ctx, id, action, consent); err != nil {
		f.Log.Warn("report tracker choice incomplete")
	}
}

// reportTrackerEvent builds the tracker payload; tests replace it to fail.
var reportTrackerEvent = report.Event

// chooseReportSend is shared by authenticated choices and persisted opt-in.
// The claim is per group, not per latest failure or message edit.
func (f *FrontEnd) chooseReportSend(ctx context.Context, id int64, action string, consent int64) error {
	destination := f.ReportTracker.Identity()
	provenance := f.reportOwnerProvenance()
	if provenance == "" {
		return nil
	}
	var claimed bool
	var pos uint64
	var thread int64
	var fingerprint string
	var sharingGeneration int64
	var facts report.Draft
	var legacy bool
	var legacyPosition uint64
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		var owner, client, recipient string
		var stopped bool
		if err := tx.QueryRowContext(ctx, `SELECT owner,client,recipient,fingerprint,stopped FROM report_offers WHERE id=? AND dm_ref<>''`, id).Scan(&owner, &client, &recipient, &fingerprint, &stopped); err != nil {
			return err
		}
		if owner != f.People.Owner() || client != f.Name {
			return nil
		}
		valid := false
		for _, identity := range f.People.IDs(owner, client) {
			if identity == recipient {
				valid = true
			}
		}
		if !valid {
			return nil
		}
		if f.reportOwnerProvenance() != provenance {
			return nil
		}
		currentGeneration, afterOffer, err := f.reportConsent(ctx, tx)
		if err != nil {
			return err
		}
		if action == "stop" {
			if currentGeneration == 0 || currentGeneration != consent {
				return nil
			}
			// Bind Stop to the opt-in generation displayed by this message.
			res, err := tx.ExecContext(ctx, `DELETE FROM report_sharing WHERE owner=? AND destination=? AND generation=?`, owner, destination, consent)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil || n == 0 {
				return err
			}

			_, err = tx.ExecContext(ctx, `UPDATE report_offers SET report_revision=report_revision+1 WHERE owner=?`, owner)
			return err
		}
		if action == "auto" {
			if stopped || currentGeneration == 0 || id <= afterOffer {
				return nil
			}
			sharingGeneration = currentGeneration
		}
		if action == "once" || action == "always" {
			var position uint64
			if err := tx.QueryRowContext(ctx, `SELECT min(pos) FROM report_failures WHERE offer=?`, id).Scan(&position); err != nil {
				return err
			}
			// Independent front ends can add older events after the preview.
			// Refuse a stale choice before claiming or granting future sharing.
			if consent <= 0 || uint64(consent) != position {
				return nil
			}
		}
		state := "summarizing"
		if action == "no" {
			state = "no"
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO report_sends(offer,destination,state,automatic,host) VALUES(?,?,?,?,?)`, id, destination, state, action == "auto", f.ReportTracker.Host())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		if action == "always" {
			if currentGeneration == 0 {
				_, err = tx.ExecContext(ctx, `INSERT INTO report_sharing(owner,destination,after_offer,generation,owner_provenance,grantor) VALUES(?,?,(SELECT max(id) FROM report_offers),?,?,?) ON CONFLICT(owner,destination) DO UPDATE SET after_offer=excluded.after_offer,generation=excluded.generation,owner_provenance=excluded.owner_provenance,grantor=excluded.grantor,revoked=0`, owner, destination, id, provenance, reportGrantor(client, recipient))
				if err != nil {
					return err
				}
				currentGeneration = id
			}
			sharingGeneration = currentGeneration
			if _, err = tx.ExecContext(ctx, `UPDATE report_offers SET report_revision=report_revision+1 WHERE owner=?`, owner); err != nil {
				return err
			}
		}

		if _, err = tx.ExecContext(ctx, `UPDATE report_offers SET report_revision=report_revision+1 WHERE id=?`, id); err != nil {
			return err
		}
		if action == "no" {
			return nil
		}
		// The first recorded failure in a group owns its sole summary turn.
		var snapshot string
		if err = tx.QueryRowContext(ctx, `SELECT f.pos,e.thread_id,f.draft FROM report_failures f JOIN events e ON e.pos=f.pos WHERE f.offer=? ORDER BY f.pos LIMIT 1`, id).Scan(&pos, &thread, &snapshot); err != nil {
			return err
		}
		legacy = snapshot == ""
		if legacy {
			var message string
			if err := tx.QueryRowContext(ctx, `SELECT message FROM report_offers WHERE id=?`, id).Scan(&message); err != nil {
				return err
			}
			var notice reportNotice
			if err := json.Unmarshal([]byte(message), &notice); err != nil {
				return err
			}
			facts = notice.Draft
			legacyPosition = notice.Position
		} else if err := json.Unmarshal([]byte(snapshot), &facts); err != nil {
			return err
		}
		claimed = true
		return nil
	})
	if err != nil || !claimed {
		return err
	}
	// Each summary_failed cause is logged with its error only: never the
	// prompt, the summary, the draft or agent output.
	d, err := f.ReportSummary(ctx, thread, pos)
	if err != nil {
		f.Log.Warn("report tracker summary failed", "err", err)
		return f.finishReportSend(ctx, id, "summary_failed")
	}
	current, factPos, err := f.ReportDraft(ctx, thread, pos)
	if err != nil {
		f.Log.Warn("report tracker draft failed", "err", err)
		return f.finishReportSend(ctx, id, "summary_failed")
	}
	if factPos != pos {
		f.Log.Warn("report tracker draft position mismatch", "err", fmt.Errorf("draft is for event %d, the failure is event %d", factPos, pos))
		return f.finishReportSend(ctx, id, "summary_failed")
	}
	if legacy {
		facts = legacyTrackerDraft(current, facts, legacyPosition == pos)
	}
	facts.Summary = report.TrackerSummaryFor(facts, d)
	payload, err := reportTrackerEvent(facts, fingerprint)
	if err != nil {
		f.Log.Warn("report tracker event failed", "err", err)
		return f.finishReportSend(ctx, id, "summary_failed")
	}
	var reserved bool
	err = f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		state := "sending"
		if action == "auto" || action == "always" {
			generation, _, err := f.reportConsent(ctx, tx)
			if err != nil {
				return err
			}
			if generation == 0 || generation != sharingGeneration {
				state = "stopped"
			}
		}
		// A changed identity mapping also voids automatic consent; name
		// the cause, which applies to a one-time send as well.
		if f.reportOwnerProvenance() != provenance {
			state = "owner_changed"
		}
		var attempts int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM report_sends WHERE reserved_at>?`, f.now().Add(-time.Hour).UnixMilli()).Scan(&attempts); err != nil {
			return err
		}
		if attempts >= 20 {
			state = "limited"
		}
		if state == "sending" {
			res, err := tx.ExecContext(ctx, `UPDATE report_sends SET state=?,payload=?,reserved_at=? WHERE offer=? AND state='summarizing'`, state, string(payload), f.now().UnixMilli(), id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			reserved = n == 1
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE report_sends SET state=? WHERE offer=? AND state='summarizing'`, state, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE report_offers SET report_revision=report_revision+1 WHERE id=?`, id)
		return err
	})
	if err != nil || !reserved {
		return err
	}
	state := "sent"
	if err = f.ReportTracker.Send(ctx, payload); err != nil {
		state = "unconfirmed"
	}
	return f.finishReportSend(ctx, id, state)
}

func (f *FrontEnd) finishReportSend(ctx context.Context, id int64, state string) error {
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return f.Outbox.Store.Update(save, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(save, `UPDATE report_sends SET state=? WHERE offer=?`, state, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(save, `UPDATE report_offers SET report_revision=report_revision+1 WHERE id=?`, id)
		return err
	})
}

func (f *FrontEnd) automaticReports(ctx context.Context) error {
	if f.ReportTracker == nil || f.ReportSummary == nil {
		return nil
	}
	generation, after, err := f.reportConsent(ctx, f.Outbox.Store.DB)
	if err != nil || generation == 0 {
		return err
	}
	rows, err := f.Outbox.Store.DB.QueryContext(ctx, `SELECT o.id FROM report_offers o LEFT JOIN report_sends s ON s.offer=o.id WHERE o.owner=? AND o.client=? AND o.dm_ref<>'' AND o.stopped=0 AND s.offer IS NULL AND o.id>? ORDER BY o.id`, f.People.Owner(), f.Name, after)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := f.chooseReportSend(ctx, id, "auto", 0); err != nil {
			return err
		}
	}
	return nil
}

// The group count and latest thread are navigation; consent covers the first
// failure's immutable facts, which also own the sole summary/send claim.
func (f *FrontEnd) trackerPreviewDraft(ctx context.Context, o reportOffer) (report.Draft, uint64, error) {
	var pos uint64
	var thread int64
	var snapshot string
	if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT f.pos,e.thread_id,f.draft FROM report_failures f JOIN events e ON e.pos=f.pos WHERE f.offer=? ORDER BY f.pos LIMIT 1`, o.id).Scan(&pos, &thread, &snapshot); err != nil {
		return report.Draft{}, 0, err
	}
	if snapshot == "" {
		current, at, err := f.ReportDraft(ctx, thread, pos)
		if err != nil {
			return report.Draft{}, 0, err
		}
		if at != pos {
			return report.Draft{}, 0, report.ErrNothing
		}
		d := legacyTrackerDraft(current, o.notice.Draft, o.notice.Position == pos)
		b, err := json.Marshal(d)
		if err != nil {
			return report.Draft{}, 0, err
		}
		// Freeze recovered legacy facts before displaying them for consent.
		if _, err := f.Outbox.Store.DB.ExecContext(ctx, `UPDATE report_failures SET draft=? WHERE pos=? AND draft=''`, string(b), pos); err != nil {
			return report.Draft{}, 0, err
		}
		if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT draft FROM report_failures WHERE pos=?`, pos).Scan(&snapshot); err != nil {
			return report.Draft{}, 0, err
		}
	}
	var d report.Draft
	err := json.Unmarshal([]byte(snapshot), &d)
	return d, pos, err
}

func legacyTrackerDraft(current, offered report.Draft, sameFailure bool) report.Draft {
	// These fields are identical across the group. Other identity fields in
	// the mutable old notice belong to its latest failure, not necessarily
	// the first one. Never attribute today's or a later CLI to that failure.
	current.Version, current.Adapter, current.Reason = offered.Version, offered.Adapter, offered.Reason
	current.OS, current.Architecture, current.CLIVersion = "unknown", "unknown", "unknown"
	if sameFailure {
		headers := strings.SplitN(offered.Markdown, "\n", 9)
		for _, field := range []struct {
			value, prefix string
			target        *string
		}{{offered.OS, "- OS: ", &current.OS}, {offered.Architecture, "- Architecture: ", &current.Architecture}, {offered.CLIVersion, "- CLI version: ", &current.CLIVersion}} {
			if field.value != "" {
				*field.target = field.value
				continue
			}
			for _, line := range headers[:min(8, len(headers))] {
				if value, ok := strings.CutPrefix(line, field.prefix); ok && value != "" {
					*field.target = value
					break
				}
			}
		}
	}
	current.Markdown = fmt.Sprintf("- Hataori: %s\n- OS: %s\n- Architecture: %s\n- Agent adapter: %s\n- CLI version: %s\n- Operation: %s\n- State: %s\n- Date (UTC): %s\n- Failure reason:\n\n```text\n%s\n```\n", current.Version, current.OS, current.Architecture, current.Adapter, current.CLIVersion, current.Operation, current.State, current.Date, current.Reason)
	current.URL = ""
	return current
}
