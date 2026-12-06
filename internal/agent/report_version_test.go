package agent

import (
	"strings"
	"sync"
	"testing"
)

func TestObservedCLIVersionRejectsUntrustedOutput(t *testing.T) {
	var version ObservedCLIVersion
	if version.Load() != "" || (*ObservedCLIVersion)(nil).Load() != "" {
		t.Fatal("unread version must be unknown")
	}
	for _, valid := range []string{"0.163.0", "2.1.322", "v1.2", "123.456.789.123"} {
		version.Store(valid)
		if got := version.Load(); got != valid {
			t.Fatalf("version = %q; want %q", got, valid)
		}
	}
	for _, invalid := range []string{
		"", "dev", "main-0123456789ab", "codex-cli 0.163.0", "2.1.322 (Claude Code)",
		"1", "1000.2.3", "1.2.3.4.5", "1.2.3\nprivate", "1.2.3\n", " 1.2.3",
		"1.2.3-private", "/private/cli", "https://private.example", "[private](url)", strings.Repeat("1", 1000),
	} {
		version.Store("1.2.3")
		version.Store(invalid)
		if version.Load() != "" {
			t.Fatalf("invalid output %q retained a reportable version", invalid)
		}
	}
}

func TestObservedCLIVersionConcurrentAccess(t *testing.T) {
	var version ObservedCLIVersion
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for range 100 {
				version.Store("0.163.0")
				if got := version.Load(); got != "0.163.0" {
					t.Errorf("concurrent version = %q", got)
				}
			}
		})
	}
	workers.Wait()
}
