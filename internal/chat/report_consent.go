package chat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
)

// The entire mapping is bound conservatively: replacing, adding or removing an
// owner identity requires fresh consent, but order and front-end selection do
// not matter. Neither this private digest nor grantor is sent to the tracker.
func (f *FrontEnd) reportOwnerProvenance() string {
	ids := f.People.Identities(f.People.Owner())
	if len(ids) == 0 {
		return ""
	}
	slices.Sort(ids)
	raw, _ := json.Marshal(ids)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

type reportConsentReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (f *FrontEnd) reportConsent(ctx context.Context, q reportConsentReader) (generation, after int64, err error) {
	var provenance, grantor string
	err = q.QueryRowContext(ctx, `SELECT generation,after_offer,owner_provenance,grantor FROM report_sharing WHERE owner=? AND destination=? AND revoked=0`, f.People.Owner(), f.ReportTracker.Identity()).Scan(&generation, &after, &provenance, &grantor)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	current := f.reportOwnerProvenance()
	name, known := f.People.Resolve(grantor)
	if current == "" || provenance != current || !known || name != f.People.Owner() {
		return 0, 0, nil
	}
	return generation, after, nil
}

func reportGrantor(client, recipient string) string { return people.Join(client, recipient) }

// ReconcileReportConsent applies the active instance configuration even when
// no chat front end runs. A nil tracker retires all previous automatic grants.
func ReconcileReportConsent(ctx context.Context, st *store.Store, directory *people.Directory, tracker *report.Tracker) error {
	f := &FrontEnd{Outbox: &Outbox{Store: st}, People: directory, ReportTracker: tracker}
	return f.expireReportConsent(ctx)
}

func (f *FrontEnd) refreshReportPresentation(ctx context.Context) error {
	destination, note := "", ""
	if f.ReportTracker != nil {
		destination, note = f.ReportTracker.Identity(), f.ReportPrivacyNote
	}
	language, err := f.MessageLanguage(f.People.Owner())
	if err != nil {
		return err
	}
	configuration, _ := json.Marshal([]any{destination, note, f.ReportSummary != nil, "first-failure-choice-position", language})
	key := fmt.Sprintf("%x", sha256.Sum256(configuration))
	_, err = f.Outbox.Store.DB.ExecContext(ctx, `UPDATE report_offers SET report_revision=report_revision+1,report_presentation=? WHERE client=? AND report_presentation<>?`, key, f.Name, key)
	return err
}

// Observing an invalid mapping durably retires consent and refreshes notices;
// restoring an old configuration later must not silently reactivate the grant.
func (f *FrontEnd) expireReportConsent(ctx context.Context) error {
	return f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		var generation int64
		destination := ""
		if f.ReportTracker != nil {
			destination = f.ReportTracker.Identity()
			var err error
			generation, _, err = f.reportConsent(ctx, tx)
			if err != nil {
				return err
			}
		}
		// Retire grants outside the active configuration too: switching back
		// must not restore authority that was absent in the intervening run.
		res, err := tx.ExecContext(ctx, `UPDATE report_sharing SET revoked=1 WHERE revoked=0 AND (owner<>? OR destination<>? OR ?=0)`, f.People.Owner(), destination, generation)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE report_offers SET report_revision=report_revision+1`)
		return err
	})
}
