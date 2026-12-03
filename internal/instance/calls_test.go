package instance

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/workspace"
)

func TestScopeWorkerCallConfig(t *testing.T) {
	for _, tc := range []struct{ fields, calls, repo string }{
		{`"repo":"https://example.com/r.git"`, "worker", "https://example.com/r.git"},
		{`"calls":"worker","repo":"https://example.com/r.git"`, "worker", "https://example.com/r.git"},
		{`"calls":"conversation","repo":"https://example.com/r.git"`, "conversation", "https://example.com/r.git"},
		{`"calls":"worker"`, "worker", ""},
		{`"calls":"conversation"`, "conversation", ""},
		{`"name":"legacy"`, "conversation", ""},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			config := strings.Replace(validConfig, `"key": "c1"`, `"key": "c1",`+tc.fields, 1)
			cfg, err := ParseConfig([]byte(config))
			if err != nil {
				t.Fatal(err)
			}
			if sc := cfg.Scopes[0]; sc.Calls != tc.calls || sc.Repo != tc.repo {
				t.Fatalf("scope: %+v", sc)
			}
		})
	}
}

func TestScopeCallConfigRefusesInvalidKeys(t *testing.T) {
	for _, fields := range []string{`"calls":"unknown"`, `"calls":true`, `"repo":123`, `"repo":"-flag"`, `"repo":"not-an-address"`, `"repo":"https://example.com"`, `"repo":"ftp://example.com/r"`, `"repo":"https://example.com/r\nprivate"`} {
		key := "repo"
		if strings.Contains(fields, "calls") {
			key = "calls"
		}
		config := strings.Replace(validConfig, `"key": "c1"`, `"key": "c1",`+fields, 1)
		_, err := ParseConfig([]byte(config))
		if err == nil || !strings.Contains(err.Error(), key) || strings.ContainsAny(err.Error(), "\n\r") {
			t.Fatalf("%s: %v", fields, err)
		}
	}
	for _, address := range []string{"https://example.com/r.git", "git@example.com:owner/repo.git", "file:///fixture/repo"} {
		if err := workspace.CheckAddress(address); err != nil {
			t.Fatal(err)
		}
		config := strings.Replace(validConfig, `"key": "c1"`, `"key": "c1","repo":"`+address+`"`, 1)
		if _, err := ParseConfig([]byte(config)); err != nil {
			t.Fatal(err)
		}
	}
}
