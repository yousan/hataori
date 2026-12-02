package instance

import (
	"fmt"
	"strings"
	"testing"
)

func TestProgressLogsInheritanceAndValidation(t *testing.T) {
	base := `"owner":"x","trigger":"!go","idle":"1m","adapters":{"one":{}},"drivers":{"chat":{}}`
	for _, tc := range []struct {
		global, scope string
		want          bool
	}{
		{"", "", true}, {`,"progress_logs":true`, "", true}, {`,"progress_logs":false`, "", false},
		{`,"progress_logs":false`, `,"progress_logs":true`, true}, {`,"progress_logs":true`, `,"progress_logs":false`, false},
	} {
		raw := `{` + base + tc.global + `,"scopes":[{"key":"c","client":"chat"` + tc.scope + `}]}`
		cfg, err := ParseConfig([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Scopes[0].ProgressLogs != tc.want {
			t.Fatalf("%s: %+v", raw, cfg.Scopes[0])
		}
	}
	for _, bad := range []string{`null`, `"false"`, `0`, `[]`, `{}`} {
		for _, scope := range []bool{false, true} {
			raw := `{` + base + fmt.Sprintf(`,"progress_logs":%s`, bad) + `}`
			if scope {
				raw = `{` + base + fmt.Sprintf(`,"scopes":[{"key":"c","client":"chat","progress_logs":%s}]}`, bad)
			}
			_, err := ParseConfig([]byte(raw))
			if err == nil || !strings.Contains(err.Error(), "progress_logs") {
				t.Fatalf("invalid setting accepted: %s (%v)", raw, err)
			}
		}
	}
}
