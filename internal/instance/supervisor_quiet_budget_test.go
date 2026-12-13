package instance

import (
	"strings"
	"testing"
)

func TestSupervisorQuietHoursShareConfig(t *testing.T) {
	with := func(keys string) (*Supervisor, error) {
		c, err := ParseConfig([]byte(strings.Replace(validConfig, `"posters": ["hook-1"]`, `"posters": ["hook-1"], "supervisor": {`+keys+`}`, 1)))
		if err != nil {
			return nil, err
		}
		return c.Scopes[0].Supervisor, nil
	}
	quiet := `"quiet_hours":{"from":"23:00","to":"08:00","zone":"Asia/Tokyo"}`
	for _, keys := range []string{"", quiet} {
		sv, err := with(keys)
		if err != nil || sv.QuietHoursShare != nil {
			t.Fatalf("absent share: %+v, %v", sv, err)
		}
	}
	for _, value := range []string{"0", "0.25", "1"} {
		sv, err := with(quiet + `,"quiet_hours_share":` + value)
		if err != nil || sv.QuietHoursShare == nil {
			t.Fatalf("share %s: %+v, %v", value, sv, err)
		}
	}
	for _, keys := range []string{
		quiet + `,"quiet_hours_share":-0.1`, quiet + `,"quiet_hours_share":1.1`,
		`"quiet_hours_share":0.25`, quiet + `,"tokens_per_day":0,"quiet_hours_share":0.25`,
	} {
		if _, err := with(keys); err == nil || !strings.Contains(err.Error(), `scopes[0].supervisor.quiet_hours_share`) {
			t.Errorf("%s: %v", keys, err)
		}
	}
}
