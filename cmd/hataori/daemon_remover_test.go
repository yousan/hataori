package main

import (
	"testing"
	"time"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/workspace"
)

// The config's cleanup.check_timeout bounds the daemon's removal check
// (#1883), and a config without it keeps two minutes.
func TestDaemonRemoverTakesCheckTimeout(t *testing.T) {
	for _, tc := range []struct {
		config string
		want   time.Duration
	}{
		{`{"owner": "o", "trigger": "!go", "idle": "30m"}`, 2 * time.Minute},
		{`{"owner": "o", "trigger": "!go", "idle": "30m", "cleanup": {"check_timeout": "20m"}}`, 20 * time.Minute},
	} {
		cfg, err := instance.ParseConfig([]byte(tc.config))
		if err != nil {
			t.Fatal(err)
		}
		r := daemonRemover(workspace.Maker{Root: t.TempDir()}, cfg.Cleanup)
		if r.Timeout != tc.want {
			t.Errorf("%s: timeout %v, want %v", tc.config, r.Timeout, tc.want)
		}
	}
}
