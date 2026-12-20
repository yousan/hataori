package reportturn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/runner"
)

// The summary turn's confined launch renews an expired login first; when it
// cannot, no turn runs and the error is a login failure (#2197). The CLI is
// ../agent/codex/testdata/renew_cli.py, replaying real captures.
func TestSummaryTurnRenewsExpiredLogin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux launch only")
	}
	root := t.TempDir()
	login := filepath.Join(root, "login")
	bin := filepath.Join(root, "bin")
	parent := filepath.Join(root, "summaries")
	for _, d := range []string{login, bin, parent} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	auth := filepath.Join(login, "auth.json")
	os.WriteFile(auth, []byte("synthetic-auth"), 0600)
	expired := time.Now().Add(-9 * 24 * time.Hour)
	os.Chtimes(auth, expired, expired)
	os.WriteFile(filepath.Join(root, "fixture-mode"), []byte("fail"), 0600)
	os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CODEX_HOME", login)
	cli, err := filepath.Abs("../agent/codex/testdata/renew_cli.py")
	if err != nil {
		t.Fatal(err)
	}
	ad, err := codex.New([]byte(`{"command":"` + cli + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	text, err := Run(context.Background(), parent, host.Command{Path: os.Args[0], Args: []string{"report-test-role", "host"}}, codex.Name, ad, "gpt-6-luna", "high", "summarize", nil)
	var lost *agent.LoginError
	if !errors.As(err, &lost) || text != "" {
		t.Fatalf("want a login error, got %q, %v", text, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "fixture-refreshes")); len(b) == 0 {
		t.Fatal("the summary turn did not try to renew the login")
	}
	runs, _ := filepath.Glob(filepath.Join(parent, "report-summary-*"))
	if len(runs) != 1 {
		t.Fatal("want one summary run", runs)
	}
	if _, exists, _ := host.ReadSpec(runner.StateDir(runs[0], 1)); exists {
		t.Fatal("a session host was started")
	}
}
