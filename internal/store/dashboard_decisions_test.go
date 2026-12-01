package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestAccessDecisionMigrationPreservesLegacyRequestsWithoutGranting(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	// Exercise this exact boundary even after later migrations are added.
	step := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == dashboardDecisionMigration.Name })
	if step < 0 {
		t.Fatal("decision migration is not registered")
	}
	st, e := open(ctx, filepath.Join(root, File), migrations[:step])
	if e != nil {
		t.Fatal(e)
	}
	before := tables(t, st)
	_, e = st.DB.Exec(`INSERT INTO dashboard_access_requests (` + accessBaseColumns + `) SELECT 'legacy-request',id,'member','chat:member-fixture','scope-fixture','local','owner','source-fixture','version-fixture','pending' FROM dashboard_setup_instance`)
	if e != nil {
		t.Fatal(e)
	}
	if e := st.Close(); e != nil {
		t.Fatal(e)
	}
	st, e = open(ctx, filepath.Join(root, File), migrations[:step+1])
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	p, e := st.AccessRequest(ctx, "legacy-request")
	if e != nil {
		t.Fatal(e)
	}
	if p.Decision != "pending" || p.DecisionBy != "" || p.AuthorityVersion != "" || p.Scope != "scope-fixture" || p.Identity != "chat:member-fixture" || p.State != "pending" {
		t.Fatal("upgrade lost original intent or silently approved it")
	}
	if tables(t, st) != before {
		t.Fatal("decision migration changed the table inventory")
	}
	if _, e := st.DecideAccess(ctx, p, "approve", "owner", "authority-fixture"); e != nil {
		t.Fatal(e)
	}
	p, e = st.AccessRequest(ctx, p.Reference)
	if e != nil || p.Decision != "approved" || p.DecisionBy != "owner" || p.AuthorityVersion != "authority-fixture" {
		t.Fatal("exact owner decision was not durable")
	}
	if e := st.Close(); e != nil {
		t.Fatal(e)
	}
	latest, e := Open(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer latest.Close()
	p, e = latest.AccessRequest(ctx, p.Reference)
	if e != nil || p.Decision != "approved" || p.DecisionBy != "owner" || p.AuthorityVersion != "authority-fixture" || p.Scope != "scope-fixture" || p.Identity != "chat:member-fixture" {
		t.Fatal("later migrations changed the exact owner decision or original intent")
	}
}
