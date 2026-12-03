package instance

import (
	"strings"
	"testing"
)

func TestReportOffersConfig(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want bool
	}{{"", true}, {`"report_offers":true,`, true}, {`"report_offers":false,`, false}} {
		c, err := ParseConfig([]byte(strings.Replace(validConfig, "{", "{"+tc.key, 1)))
		if err != nil || c.ReportOffers != tc.want {
			t.Fatalf("key=%s config=%+v err=%v", tc.key, c, err)
		}
	}
	if _, err := ParseConfig([]byte(strings.Replace(validConfig, "{", `{"report_offers":"false",`, 1))); err == nil {
		t.Fatal("accepted non-boolean")
	}
}
