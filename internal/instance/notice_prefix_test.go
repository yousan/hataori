package instance

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSupervisorNoticePrefixConfig(t *testing.T) {
	with := func(keys string) (*Config, error) {
		return ParseConfig([]byte(strings.Replace(validConfig, `"posters": ["hook-1"]`,
			`"posters": ["hook-1"], "supervisor": {`+keys+`}`, 1)))
	}
	for _, prefix := range []string{"", "NOTICE: ", "通知：", "  literal space "} {
		value, _ := json.Marshal(prefix)
		c, err := with(`"notice_prefix": ` + string(value))
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Scopes[0].Supervisor.NoticePrefix; got != prefix {
			t.Errorf("prefix %q became %q", prefix, got)
		}
	}
	c, err := with("")
	if err != nil || c.Scopes[0].Supervisor.NoticePrefix != "" {
		t.Fatalf("unset prefix: %+v, %v", c, err)
	}
	for _, bad := range []string{"null", "false", "3", "[]", "{}"} {
		if _, err := with(`"notice_prefix": ` + bad); err == nil || !strings.Contains(err.Error(), "notice_prefix") {
			t.Errorf("%s: %v; want refusal naming notice_prefix", bad, err)
		}
	}
}
