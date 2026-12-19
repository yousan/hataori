package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// A summary turn refused because the agent's stored login cannot be used
// (#2197) runs on a private store; the refusal must reach the live one as a
// login outage of the reported thread, so the owner is told.
func TestSummaryLoginRefusalReachesTheLiveStore(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(`INSERT INTO threads (id,scope,key,started_by,state,created_at,updated_at) VALUES (7,'s','k','owner','failed',0,0)`); err != nil {
		t.Fatal(err)
	}
	m := &session.Machine{Store: st, LoginDir: func(string, agent.Spec) string { return "" }}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	count := func() (outages, threads, lost int) {
		st.DB.QueryRow(`SELECT count(*) FROM login_outages WHERE machine=? AND agent='codex' AND config_dir='' AND closed_at IS NULL`, store.LocalMachine).Scan(&outages)
		st.DB.QueryRow(`SELECT count(*) FROM login_outage_threads WHERE thread_id=7`).Scan(&threads)
		st.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id=7 AND kind=?`, string(session.KindLoginLost)).Scan(&lost)
		return
	}

	summaryLoginLost(ctx, m, 7, errors.New("report summary turn failed; no report was submitted: report summary turn did not complete"), log)
	if o, th, l := count(); o+th+l != 0 {
		t.Fatalf("another failure recorded a login outage: %d %d %d", o, th, l)
	}

	refused := fmt.Errorf("report summary turn failed; no report was submitted: %w", &agent.LoginError{Agent: "codex", Err: errors.New("refresh failed")})
	summaryLoginLost(ctx, m, 7, refused, log)
	summaryLoginLost(ctx, m, 7, refused, log) // a second request joins the open outage
	if o, th, l := count(); o != 1 || th != 1 || l != 1 {
		t.Fatalf("login outage not recorded once: outages %d, threads %d, login_lost %d", o, th, l)
	}
}
