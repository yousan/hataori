package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

func TestReportCommandOfflineReadOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,title,repo,started_by,state,created_at,updated_at) VALUES(1,'scope-marker','key-marker','title-marker','repo-marker','person-marker','failed',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,first_input) VALUES(1,1,'codex','failed',1,1,'conversation-marker')`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope-marker','',1,1796083200000,'state','{"session":1,"from":"creating","to":"failed","reason":"resume: runner: confined launch refused","detail":"prompt-marker"}')`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Offers are an independent opt-out. The offline draft remains available
	// even with the switch disabled (and never parses this configuration).
	if err := os.Mkdir(filepath.Join(root, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "hataori.json"), []byte(`{"report_offers":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, store.File))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"report", "1", "--root", root}, {"report", "--root", root, "#1"}} {
		var out, stderr bytes.Buffer
		if code := run(args, &out, &stderr); code != 0 {
			t.Fatalf("exit=%d: %s", code, &stderr)
		}
		if strings.Contains(out.String(), "marker") || !strings.Contains(out.String(), "github.com/yousan/hataori/issues/new?") || !strings.Contains(out.String(), "Agent adapter: codex") {
			t.Fatalf("bad draft: %s", &out)
		}
	}
	after, _ := os.ReadFile(filepath.Join(root, store.File))
	if !bytes.Equal(before, after) {
		t.Fatal("report modified database")
	}
	if _, err := os.Stat(filepath.Join(root, "config.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected configuration access")
	}
	s, err = store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE threads SET state='idle' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	var out, stderr bytes.Buffer
	if code := run([]string{"report", "1", "--root", root}, &out, &stderr); code == 0 || !strings.Contains(out.String(), "nothing to report") {
		t.Fatalf("exit=%d output=%s error=%s", code, &out, &stderr)
	}
}

func TestReportCommandMissingRootCreatesNothing(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "missing")
	var out, stderr bytes.Buffer
	if run([]string{"report", "1", "--root", root}, &out, &stderr) == 0 {
		t.Fatal("accepted missing database")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("created root")
	}
	if strings.Contains(stderr.String(), root) {
		t.Fatal("echoed private path")
	}
}
