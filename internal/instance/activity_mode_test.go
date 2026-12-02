package instance

import (
	"testing"

	"github.com/yousan/hataori/internal/activity"
)

func TestProgressModesPolicy(t *testing.T) {
	base := `"owner":"x","trigger":"!go","idle":"1m","adapters":{"one":{}},"drivers":{"chat":{}}`
	for _, tc := range []struct {
		global, scope string
		want          activity.Mode
	}{
		{"", "", activity.FinalOnly},
		{`,"progress_logs":true`, "", activity.FinalOnly},
		{`,"progress_logs":false`, "", activity.Off},
		{`,"progress_log_mode":"streaming"`, "", activity.Streaming},
		{`,"progress_log_mode":"off"`, `,"progress_logs":true`, activity.FinalOnly},
		{`,"progress_logs":false`, `,"progress_log_mode":"streaming"`, activity.Streaming},
		{`,"progress_log_mode":"streaming"`, `,"progress_log_mode":"off"`, activity.Off},
	} {
		cfg, err := ParseConfig([]byte(`{` + base + tc.global + `,"scopes":[{"key":"c","client":"chat"` + tc.scope + `}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Scopes[0].ProgressLogMode != tc.want || cfg.Scopes[0].ProgressLogs != (tc.want != activity.Off) {
			t.Fatalf("%+v", cfg.Scopes[0])
		}
	}
	for _, bad := range []string{`""`, `"STREAMING"`, `"unknown"`, `true`, `null`, `[]`, `{}`} {
		for _, scope := range []bool{false, true} {
			raw := `{` + base + `,"progress_log_mode":` + bad + `}`
			if scope {
				raw = `{` + base + `,"scopes":[{"key":"c","client":"chat","progress_log_mode":` + bad + `}]}`
			}
			if _, err := ParseConfig([]byte(raw)); err == nil {
				t.Fatalf("accepted %s", raw)
			}
		}
	}
	for _, raw := range []string{
		`{` + base + `,"progress_logs":true,"progress_log_mode":"final-only"}`,
		`{` + base + `,"scopes":[{"key":"c","client":"chat","progress_logs":false,"progress_log_mode":"streaming"}]}`,
	} {
		if _, err := ParseConfig([]byte(raw)); err == nil {
			t.Fatalf("accepted ambiguous %s", raw)
		}
	}
}
