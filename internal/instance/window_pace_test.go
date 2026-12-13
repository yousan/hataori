package instance

import (
	"strings"
	"testing"
)

func TestSupervisorWindowPaceConfig(t *testing.T) {
	parse := func(keys string) (*Supervisor, error) {
		c, err := ParseConfig([]byte(strings.Replace(validConfig, `"posters": ["hook-1"]`, `"posters": ["hook-1"], "supervisor": {`+keys+`}`, 1)))
		if err != nil {
			return nil, err
		}
		return c.Scopes[0].Supervisor, nil
	}
	for _, keys := range []string{"", `"window_pace": false`} {
		s, err := parse(keys)
		if err != nil || s.WindowPace || s.WindowMargin != 5 || s.WindowStop != 95 || s.TokensPerDay != DefaultTokensPerDay {
			t.Fatal("default compatibility", s, err)
		}
	}
	s, err := parse(`"window_pace": true, "window_margin": 4.9, "window_stop": 97.5, "tokens_per_day": 0, "sends_per_hour": 0`)
	if err != nil || !s.WindowPace || s.WindowMargin != 4.9 || s.WindowStop != 97.5 || s.TokensPerDay != 0 || s.SendsPerHour != 0 {
		t.Fatal("explicit settings", s, err)
	}
	s, err = parse(`"window_margin": 0, "window_stop": 0`)
	if err != nil || s.WindowPace || s.WindowMargin != 0 || s.WindowStop != 0 {
		t.Fatal("explicit zeros", s, err)
	}
	for _, key := range []string{"window_margin", "window_stop"} {
		for _, bad := range []string{"-0.1", "100.1"} {
			if _, err := parse(`"` + key + `": ` + bad); err == nil || !strings.Contains(err.Error(), "scopes[0].supervisor."+key) {
				t.Fatal("invalid option did not name key", key, bad, err)
			}
		}
	}
	for _, bad := range []string{`"window_pace": "on"`, `"window_stop": "95"`, `"window_margin": true`} {
		if _, err := parse(bad); err == nil {
			t.Fatal("invalid type accepted", bad)
		}
	}
}
