package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

func TestTrustWithdrawalAuthorityExactRecordAndRemoval(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	ctx := context.Background()
	insert := func(id int64, scope string) {
		t.Helper()
		if _, err := f.core.Store.DB.Exec(`INSERT INTO trusted_files(id,scope,repo,file,trusted_by,created_at) VALUES(?,?, 'https://example.test/garden.git','.mcp.json','owner',1000)`, id, scope); err != nil {
			t.Fatal(err)
		}
	}
	insert(1, "s")
	insert(2, "other")
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}
	a := f.core.As(caller).(control.TrustWithdrawals)
	current, err := a.TrustWithdrawal(ctx, "s", 1)
	if err != nil || current.Record.ID != 1 || current.Record.File != ".mcp.json" || current.Version == "" {
		t.Fatal(current, err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatal("read launched worker")
	}
	for _, mutate := range []func(*control.Caller){
		func(c *control.Caller) { c.Principal = "other" }, func(c *control.Caller) { c.Principal = "" }, func(c *control.Caller) { c.Scopes = []string{"other"} }, func(c *control.Caller) { c.May = 0 },
		func(c *control.Caller) { c.Via = "plugin" }, func(c *control.Caller) { c.From = "chat:agent" }, func(c *control.Caller) { c.Propose = true }, func(c *control.Caller) { c.NoText = true }, func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Trusts"}} },
	} {
		denied := caller
		mutate(&denied)
		api := f.core.As(denied).(control.TrustWithdrawals)
		if _, err := api.TrustWithdrawal(ctx, "s", 1); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("read accepted", denied, err)
		}
		if _, err := api.WithdrawTrust(ctx, "s", 1, current.Version, 1); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("withdraw accepted", denied, err)
		}
	}
	ro := caller
	ro.May = control.OpRead
	if _, err := f.core.As(ro).(control.TrustWithdrawals).WithdrawTrust(ctx, "s", 1, current.Version, 1); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("readonly withdrew", err)
	}
	if _, err := a.TrustWithdrawal(ctx, "other", 2); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("cross-scope read", err)
	}
	if _, err := a.WithdrawTrust(ctx, "other", 2, current.Version, 2); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("cross-scope write", err)
	}
	if _, err := a.TrustWithdrawal(ctx, "s", 2); !errors.Is(err, ErrNotFound) {
		t.Fatal("other record leaked", err)
	}
	if _, err := a.WithdrawTrust(ctx, "s", 2, current.Version, 2); !errors.Is(err, ErrNotFound) {
		t.Fatal("other record removed", err)
	}
	if _, err := a.WithdrawTrust(ctx, "s", 1, current.Version, 2); !errors.Is(err, control.ErrTrustInvalid) {
		t.Fatal("unconfirmed", err)
	}
	for _, v := range []string{"", "stale"} {
		if _, err := a.WithdrawTrust(ctx, "s", 1, v, 1); !errors.Is(err, control.ErrTrustConflict) {
			t.Fatal("stale accepted", err)
		}
	}
	// Reuse the ID and every visible value, including timestamp. Only generation
	// distinguishes a newly trusted record from the previously confirmed one.
	if _, err := f.core.Store.DB.Exec(`DELETE FROM trusted_files WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.TrustWithdrawal(ctx, "s", 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("vanished read", err)
	}
	if _, err := a.WithdrawTrust(ctx, "s", 1, current.Version, 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("vanished write", err)
	}
	insert(1, "s")
	replaced, err := a.TrustWithdrawal(ctx, "s", 1)
	if err != nil || replaced.Record != current.Record || replaced.Version == current.Version {
		t.Fatal("reused record generation", replaced, err)
	}
	if _, err := a.WithdrawTrust(ctx, "s", 1, current.Version, 1); !errors.Is(err, control.ErrTrustConflict) {
		t.Fatal("ABA removed new record", err)
	}
	if _, err := f.core.Store.DB.Exec(`UPDATE trusted_files SET file='.mcp.json' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	changed, err := a.TrustWithdrawal(ctx, "s", 1)
	if err != nil || changed.Version == replaced.Version {
		t.Fatal("update generation unchanged", err)
	}
	saved, err := a.WithdrawTrust(ctx, "s", 1, changed.Version, 1)
	if err != nil || !saved.Removed || saved.ID != 1 || saved.Scope != "s" {
		t.Fatal("withdraw", saved, err)
	}
	if _, err := a.TrustWithdrawal(ctx, "s", 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("read-back still trusted", err)
	}
	actual, err := f.core.TrustedFiles(ctx, "s", "https://example.test/garden.git")
	if err != nil || len(actual) != 0 {
		t.Fatal("launch read-back still trusted", actual, err)
	}
	var others int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM trusted_files WHERE id=2`).Scan(&others); err != nil || others != 1 {
		t.Fatal("other trust lost", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatal("withdraw changed worker")
	}
	f.core.People = people.New(nil, "new-owner", nil)
	if _, err := a.TrustWithdrawal(ctx, "s", 1); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("old owner read", err)
	}
}

func TestTrustWithdrawalStorageErrorDoesNotRemoveRecord(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	ctx := context.Background()
	if _, err := f.core.Store.DB.Exec(`INSERT INTO trusted_files(scope,repo,file,trusted_by,created_at) VALUES('s','fixture','.mcp.json','owner',1000)`); err != nil {
		t.Fatal(err)
	}
	a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}).(control.TrustWithdrawals)
	initial, err := a.TrustWithdrawal(ctx, "s", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER fixture_refuse_delete BEFORE DELETE ON trusted_files BEGIN SELECT RAISE(ABORT,'synthetic refusal'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WithdrawTrust(ctx, "s", 1, initial.Version, 1); err == nil {
		t.Fatal("storage refusal claimed success")
	}
	actual, err := a.TrustWithdrawal(ctx, "s", 1)
	if err != nil || actual != initial {
		t.Fatal("error changed record", actual, err)
	}
}
