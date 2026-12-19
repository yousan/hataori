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

func TestReportTrackerConfig(t *testing.T) {
	c, err := ParseConfig([]byte(validConfig))
	if err != nil || c.ReportDSN != "" || c.ReportPrivacyNote != "" {
		t.Fatal("tracker defaults are not empty")
	}
	c, err = ParseConfig([]byte(strings.Replace(validConfig, "{", `{"report_dsn":" https://fixture-key@tracker.invalid/1 ","report_privacy_note":" Kept briefly. ",`, 1)))
	if err != nil || c.ReportDSN != "https://fixture-key@tracker.invalid/1" || c.ReportPrivacyNote != "Kept briefly." {
		t.Fatalf("tracker config: %v", err)
	}
	_, err = ParseConfig([]byte(strings.Replace(validConfig, "{", `{"report_dsn":"http://fixture-secret@tracker.invalid/1",`, 1)))
	if err == nil || !strings.Contains(err.Error(), "report_dsn") || strings.Contains(err.Error(), "fixture-secret") {
		t.Fatalf("unsafe invalid DSN error: %v", err)
	}
	_, err = ParseConfig([]byte(strings.Replace(validConfig, "{", `{"report_privacy_note":"`+strings.Repeat("a", 501)+`",`, 1)))
	if err == nil {
		t.Fatal("unbounded note")
	}
}
