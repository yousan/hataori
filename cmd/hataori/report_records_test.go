package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
)

// The report of a removed thread is the same before and after its
// session's records are compressed: recorded output of a real agent stands
// for them.
func TestReportOfARemovedThreadKeepsAcrossCompression(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,title,repo,started_by,state,created_at,updated_at) VALUES(1,'s','k','t','r','p','removed',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at,first_input) VALUES(1,1,'claude-code','removed',1,1,'')`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('s','',1,1796083200000,'state','{"session":1,"from":"running","to":"failed","reason":"agent exited"}')`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('s','',1,1796083300000,'state','{"session":1,"from":"failed","to":"closed","reason":"command"}')`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('s','',1,1796083400000,'state','{"session":1,"from":"closed","to":"removed","reason":"command"}')`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dir := runner.StateDir(root, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		host.TerminalLog: "../../internal/agent/claudecode/testdata/2.1.341/trust/terminal.raw",
		host.EventsFile:  "../../internal/agent/codex/testdata/0.173.0/supervisor_astra_verified/wire.jsonl",
	} {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report := func() (int, string, string) {
		var out, stderr bytes.Buffer
		code := run([]string{"report", "1", "--root", root}, &out, &stderr)
		return code, out.String(), stderr.String()
	}
	code, out, stderr := report()
	if out == "" {
		t.Fatalf("no report: exit %d, %s", code, stderr)
	}
	if err := host.CompressKept(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, host.EventsFile+host.CompressedSuffix)); err != nil {
		t.Fatal(err)
	}
	if c2, o2, e2 := report(); c2 != code || o2 != out || e2 != stderr {
		t.Fatalf("after compression: exit %d %q %q; before: exit %d %q %q", c2, o2, e2, code, out, stderr)
	}
}
