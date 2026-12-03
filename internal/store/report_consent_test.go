package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestReportConsentUpgradeRequiresFreshGrant(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	step := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "report_consent_provenance" })
	if step < 0 {
		t.Fatal("missing migration")
	}
	st, err := open(ctx, path, migrations[:step])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.DB.Exec(`INSERT INTO report_sharing(owner,destination,after_offer,generation) VALUES('owner','destination',9,7)`); err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var provenance, grantor string
	var after, generation int
	if err = st.DB.QueryRow(`SELECT owner_provenance,grantor,after_offer,generation FROM report_sharing`).Scan(&provenance, &grantor, &after, &generation); err != nil {
		t.Fatal(err)
	}
	if provenance != "" || grantor != "" || after != 9 || generation != 7 {
		t.Fatal("migration fabricated provenance or lost historical grant")
	}
}
