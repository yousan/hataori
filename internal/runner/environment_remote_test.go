package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
)

func TestRepositoryEnvironmentRemoteLaunchDiagnostic(t *testing.T) {
	for _, matching := range []bool{false, true} {
		name := "unmatched"
		if matching {
			name = "matching"
		}
		t.Run(name, func(t *testing.T) {
			var records string
			f, _ := remoteFixture(t, false, func(c *fake.Config) {
				records = c.Record
				c.Env = []string{"LANG=worker-lang"}
			})
			repo := "other"
			if matching {
				repo = "fixture"
			}
			f.run.RepositoryEnv = map[string]map[string]string{repo: {"GOFLAGS": "-trimpath", "REPOSITORY_SECRET": "private-value", "LANG": "repo-lang"}}
			seedRemote(t, f, 1, "reply remote")
			waitFor(t, "remote turn", 15*time.Second, f.has("turn_ended", 1))
			files, err := filepath.Glob(filepath.Join(records, "start-*.json"))
			if err != nil || len(files) != 1 {
				t.Fatalf("startup records: %d, %v; want exactly 1", len(files), err)
			}
			b, err := os.ReadFile(files[0])
			if err != nil {
				t.Fatal(err)
			}
			var got struct{ Env []string }
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(got.Env, "LANG=worker-lang") {
				t.Fatal("worker-local environment was not preserved")
			}
			for _, kv := range got.Env {
				if strings.HasPrefix(kv, "GOFLAGS=") || strings.HasPrefix(kv, "REPOSITORY_SECRET=") || kv == "LANG=repo-lang" {
					t.Fatal("repository environment crossed the worker boundary")
				}
			}
			log := f.log.String()
			want := 0
			if matching {
				want = 1
			}
			if got := strings.Count(log, "repository environment is not applied on a remote machine"); got != want {
				t.Errorf("diagnostics: %d; want %d", got, want)
			}
			if strings.Contains(log, "private-value") || strings.Contains(log, "REPOSITORY_SECRET") || strings.Contains(log, "-trimpath") {
				t.Fatal("repository environment leaked into the log")
			}
		})
	}
}
