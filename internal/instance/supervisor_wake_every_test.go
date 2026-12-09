package instance

import (
	"strings"
	"testing"
	"time"
)

func TestSupervisorWakeEveryConfig(t *testing.T) {
	with := func(keys string) (*Supervisor, error) {
		c, err := ParseConfig([]byte(strings.Replace(validConfig, `"posters": ["hook-1"]`, `"posters": ["hook-1"], "supervisor": {`+keys+`}`, 1)))
		if err != nil {
			return nil, err
		}
		return c.Scopes[0].Supervisor, nil
	}
	for keys, want := range map[string]time.Duration{"": 0, `"wake_every":"0"`: 0, `"wake_every":"10m"`: 10 * time.Minute} {
		if sv, err := with(keys); err != nil || sv.WakeEvery != want {
			t.Errorf("%s: %v, %v; want %v", keys, sv, err, want)
		}
	}
	for _, keys := range []string{`"wake_every":"-1m"`, `"wake_every":"often"`} {
		if _, err := with(keys); err == nil || !strings.Contains(err.Error(), "scopes[0].supervisor.wake_every") {
			t.Errorf("%s: %v", keys, err)
		}
	}
}
