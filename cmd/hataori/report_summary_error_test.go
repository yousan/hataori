package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
)

// This is an isolated command-policy test, with no real CLI or agent output.
func TestReportCommandSummaryFailureShowsCause(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	for _, dir := range []string{"state", "config"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'scope','failure','owner','failed',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'unconfigured-fixture','failed',1,1)`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope','',1,1,'state','{"session":1,"from":"running","to":"failed","reason":"crashed"}')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), []byte(`{"owner":"owner-fixture","trigger":"!go","idle":"1h","report_offers":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, store.File))
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("requested-summary-cause-marker")
	calls := 0
	request := func(gotCtx context.Context, gotRoot string, cfg *instance.Config, db *sql.DB, thread int64, position uint64, identity func(string) agent.ReportIdentity) (report.Draft, error) {
		calls++
		if gotCtx != ctx || gotRoot != root || cfg == nil || db == nil || thread != 1 || position == 0 || identity == nil {
			t.Fatal("incorrect summary request")
		}
		return report.Draft{Markdown: "must-not-print-draft-marker", URL: "https://example.invalid/unsubmitted-issue"}, cause
	}
	var out, stderr bytes.Buffer
	code := reportMainWithSummary(ctx, []string{"1", "--summary", "--root", root}, &out, &stderr, request)
	if code != exitError || calls != 1 || out.Len() != 0 {
		t.Fatalf("code=%d calls=%d stdout=%q stderr=%q", code, calls, &out, &stderr)
	}
	for _, want := range []string{cause.Error(), "summary unavailable or failed; no report was submitted", "agent quota"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q: %s", want, &stderr)
		}
	}
	for _, forbidden := range []string{"must-not-print-draft-marker", "https://example.invalid/unsubmitted-issue"} {
		if strings.Contains(stderr.String(), forbidden) {
			t.Errorf("failed request printed draft field %q", forbidden)
		}
	}
	after, err := os.ReadFile(filepath.Join(root, store.File))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("failed summary modified original state database")
	}
}
