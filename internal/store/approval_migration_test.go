package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func TestApprovalInputMigrationFreezesOnlyExistingMatchingReceipts(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	step := slices.IndexFunc(migrations, func(m Migration) bool { return m.Name == approvalInputMigration.Name })
	if step < 0 {
		t.Fatal("approval input migration is not registered")
	}
	st, err := open(ctx, filepath.Join(root, File), migrations[:step])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','asker','owner','idle',1,1),(2,'s','target','owner','running',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(20,2,'fake','running',1,1)`,
		`INSERT INTO approvals(handle,asks_in,action,target,session_id,turn_id,reason,marked,principal,from_id,state,opened_at) VALUES
		 ('accepted',1,'interrupt',2,20,30,'urgent','supervisor'||char(10)||'urgent','sv','supervisor:s','open',1),
		 ('other-target',1,'interrupt',2,20,30,'urgent','urgent','sv','supervisor:s','open',1),
		 ('other-session',1,'interrupt',2,20,30,'urgent','urgent','sv','supervisor:s','open',1),
		 ('no-receipt',1,'interrupt',2,20,30,'urgent','urgent','sv','supervisor:s','open',1),
		 ('closed',1,'interrupt',2,20,30,'urgent','urgent','sv','supervisor:s','refused',1)`,
		`INSERT INTO inbox(key,data,accepted_at) VALUES
		 ('send:s'||char(0)||'approval:other-target','{"thread":3,"session":20,"text":"unrelated"}',1),
		 ('send:s'||char(0)||'approval:other-session','{"thread":2,"session":21,"text":"unrelated"}',1),
		 ('send:s'||char(0)||'approval:closed','{"thread":2,"session":20,"text":"urgent"}',1)`,
		`INSERT INTO pending_inputs(id,session_id,request,data,written) VALUES(1,20,'','{"text":"supervisor\nurgent"}',0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Update(ctx, func(tx *Tx) error {
		_, err := tx.Accept(ctx, "send:s\x00approval:accepted", []byte(`{"thread":2,"session":20,"text":"supervisor\nurgent"}`))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var storage string
	if err := st.DB.QueryRow(`SELECT typeof(data) FROM inbox WHERE key = ?`, "send:s\x00approval:accepted").Scan(&storage); err != nil || storage != "blob" {
		t.Fatalf("legacy acceptance storage: %q, %v", storage, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		for _, name := range []string{"accepted", "other-target", "other-session", "no-receipt", "closed"} {
			var n int
			if err := st.DB.QueryRow(`SELECT count(*) FROM inbox WHERE key = ?`, LegacyApprovalInputPrefix+name).Scan(&n); err != nil {
				t.Fatal(err)
			}
			want := 0
			if name == "accepted" {
				want = 1
			}
			if n != want {
				t.Errorf("frozen legacy receipt %s: %d, want %d", name, n, want)
			}
		}
		var data string
		var written int
		if err := st.DB.QueryRow(`SELECT data,written FROM pending_inputs WHERE id=1`).Scan(&data, &written); err != nil || data != `{"text":"supervisor\nurgent"}` || written != 0 {
			t.Fatalf("migration changed queued work: %q %d %v", data, written, err)
		}
	}
	check()
	// A caller cannot add another legacy case after the one-time snapshot,
	// including for a request that already existed before the upgrade.
	if _, err := st.DB.Exec(`INSERT INTO inbox(key,data,accepted_at) VALUES('send:s'||char(0)||'approval:no-receipt','{"thread":2,"session":20,"text":"unrelated"}',2)`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	check()
}
