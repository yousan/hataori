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

// The deployed main schema ends at dashboard channel names. It must retain
// every existing step and upgrade through the tracker steps and the complete
// appended migration prefix.
func TestReportTrackerUpgradeFromCurrentMain(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	mainSteps := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == "dashboard channel names" }) + 1
	if mainSteps == 0 {
		t.Fatal("missing main schema boundary")
	}
	for i, name := range []string{"report_tracker", "report_consent_provenance", "report_tracker_context"} {
		if migrations[mainSteps+i].Name != name {
			t.Fatalf("step %d: want %s", mainSteps+i+1, name)
		}
	}
	st, err := open(ctx, path, migrations[:mainSteps])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO dashboard_channel_names(scope,binding,name,revision) VALUES('fixture','binding','name',1)`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = open(ctx, path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if version, err := st.Version(ctx); err != nil || version != len(migrations) {
		t.Fatalf("version %d: %v", version, err)
	}
	var name string
	if err := st.DB.QueryRow(`SELECT name FROM dashboard_channel_names WHERE scope='fixture'`).Scan(&name); err != nil || name != "name" {
		t.Fatalf("main data changed: %q %v", name, err)
	}
	for _, query := range []string{
		`SELECT report_revision,report_shown_revision,report_presentation FROM report_offers`,
		`SELECT owner_provenance,grantor,revoked FROM report_sharing`,
		`SELECT host FROM report_sends`,
		`SELECT draft FROM report_failures`,
		`SELECT outside_key,tool_key FROM sessions`,
		`SELECT outside FROM turns`,
		`SELECT outside FROM supervisor_reminders`,
		`SELECT source FROM conversation_marks`,
	} {
		rows, err := st.DB.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	t.Logf("main schema %d; tracker steps %d-%d; complete schema %d", mainSteps, mainSteps+1, mainSteps+3, len(migrations))
}
