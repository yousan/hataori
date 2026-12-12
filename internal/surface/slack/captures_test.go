package slack

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestCaptureTools(t *testing.T) {
	cmd := exec.Command("python3", "-m", "unittest", "discover", "-s", "testdata", "-p", "test_*.py")
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("capture tool checks: %v\n%s", err, out)
	}
}

var (
	slackID     = regexp.MustCompile(`\b(?:[UTCAFBGDWE][A-Z0-9]{8,}|Ev[A-Za-z0-9]{8,})\b`)
	tokenShape  = regexp.MustCompile(`(?:xox[bpe]-|xapp-)[A-Za-z0-9-]+`)
	urlShape    = regexp.MustCompile(`(?:https?|wss)://[^\s<>|"\\]+`)
	emailShape  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	actionNonce = regexp.MustCompile(`ui_deadline_[0-9a-f]{32}`)
	slackTime   = regexp.MustCompile(`^[0-9]{10}\.[0-9]{6}$`)
)

var slackTimeKeys = map[string]bool{
	"ts": true, "thread_ts": true, "event_ts": true, "action_ts": true,
	"message_ts": true, "deleted_ts": true, "last_read": true, "latest_reply": true,
	"timestamp": true, "oldest": true, "msgTs": true,
}

func normalizedSlackTime(value any) bool {
	if s, ok := value.(string); ok {
		if s == "0000000000.000000" {
			return true
		}
		if !slackTime.MatchString(s) {
			return false
		}
		n, err := strconv.ParseFloat(s, 64)
		return err == nil && n >= 1000000000 && n < 1010000000
	}
	if n, ok := value.(float64); ok {
		return n == 0 || (n >= 1000000000 && n < 1010000000)
	}
	return false
}

// Never include the matching value in failures: it might be a credential.
func captureLeaks(data string) []string {
	var found []string
	var document any
	if json.Unmarshal([]byte(data), &document) == nil {
		var checkDomain func(any)
		checkDomain = func(value any) {
			switch value := value.(type) {
			case map[string]any:
				for key, child := range value {
					if (slackTimeKeys[key] || key == "event_time" || key == "created" || key == "updated") &&
						!normalizedSlackTime(child) {
						found = append(found, "Slack timestamp outside normalized window")
					}
					if key == "bot_profile" {
						if profile, ok := child.(map[string]any); ok {
							if updated, exists := profile["updated"]; exists && updated != float64(0) {
								found = append(found, "stable bot-profile timestamp anchor")
							}
						}
					}
					if requestID, ok := child.(string); key == "x-slack-req-id" && ok &&
						!regexp.MustCompile(`^opaque-[0-9]+$`).MatchString(requestID) {
						found = append(found, "unredacted request ID")
					}
					if domain, ok := child.(string); key == "domain" && ok && domain != "" &&
						!regexp.MustCompile(`^name-[0-9]+$`).MatchString(domain) {
						found = append(found, "unredacted workspace domain")
					}
					if n, ok := child.(float64); ok &&
						((key == "unix_ns" && n >= 1100000000e9) ||
							((key == "date" || key == "origin" || key == "stoppedDate") && n >= 1100000000e3)) {
						found = append(found, "unshifted UI/wire clock")
					}
					if s, ok := child.(string); key == "messageText" && ok &&
						regexp.MustCompile(`\b[0-9]{1,2}:[0-9]{2}\s*[AP]M\b`).MatchString(s) {
						found = append(found, "rendered wall-clock time")
					}
					checkDomain(child)
				}
			case []any:
				for _, child := range value {
					checkDomain(child)
				}
			}
		}
		checkDomain(document)
	}
	if tokenShape.MatchString(data) {
		found = append(found, "token-shaped string")
	}
	if actionNonce.MatchString(data) {
		found = append(found, "unredacted generated action nonce")
	}
	for _, id := range slackID.FindAllString(data, -1) {
		num := id[1:]
		if strings.HasPrefix(id, "Ev") {
			num = id[2:]
		}
		n, err := strconv.Atoi(num)
		if err != nil || len(num) != 10 || n < 1 || n > 999 {
			found = append(found, "ID outside placeholder range")
		}
	}
	for _, u := range urlShape.FindAllString(data, -1) {
		if !regexp.MustCompile(`^https://example\.invalid/redacted-url-[0-9]+$`).MatchString(u) {
			found = append(found, "unredacted URL")
		}
	}
	for _, mail := range emailShape.FindAllString(data, -1) {
		if !regexp.MustCompile(`^user[0-9]+@example\.com$`).MatchString(mail) {
			found = append(found, "unredacted email")
		}
	}
	if strings.Contains(data, "/home/") || strings.Contains(data, "/Users/") {
		found = append(found, "home path")
	}
	return found
}

func TestCapturesAreScrubbed(t *testing.T) {
	files, err := filepath.Glob("testdata/captures/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal("no captures")
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(b) {
			t.Errorf("%s: invalid JSON", path)
		}
		for _, leak := range captureLeaks(string(b)) {
			t.Errorf("%s: %s", path, leak)
		}
	}
}

func TestLeakShapes(t *testing.T) {
	for _, prefix := range []string{"xoxb", "xoxp", "xapp", "xoxe"} {
		if len(captureLeaks(prefix+"-"+strings.Repeat("Ab9", 6))) == 0 {
			t.Errorf("missed %s token shape", prefix)
		}
	}
	for _, s := range []string{
		"UABCDEF1234", "https://files.slack.com/files-pri/test", "https://example.com/?signature=secret",
		"someone@corp.example", "/home/someone/file", "/Users/someone/file",
		`<https://files.slack.com/files-pri/test|test link label>`,
		`<https://example.invalid/redacted-url-1|https://files.slack.com/files-pri/test>`,
		`<https://example.invalid/redacted-url-1?signature=secret|test link label>`,
		`{"payload":{"team":{"domain":"test-workspace-domain"}}}`,
		"ui_deadline_" + strings.Repeat("a", 32),
		`{"clock":{"unix_ns":1700000000000000000}}`,
		`{"browser":{"date":1700000000000,"origin":1700000000000}}`,
		`{"stoppedDate":1700000000000}`,
		`{"messageText":"APP 4:14 PM"}`,
		`{"ts":"2700000000.123456"}`,
		`{"latest_reply":"-1.000000"}`,
		`{"event_time":2700000000}`,
		`{"bot_profile":{"updated":1000000000}}`,
		`{"headers":{"x-slack-req-id":"test-request-id"}}`,
	} {
		if len(captureLeaks(s)) == 0 {
			t.Error("missed leak shape")
		}
	}
	for _, s := range []string{
		`U0000000001 Ev0000000002 https://example.invalid/redacted-url-1 user1@example.com`,
		`<https://example.invalid/redacted-url-1|test link label>`,
		`{"payload":{"team":{"domain":"name-1"}}}`,
		`{"clock":{"unix_ns":1000000000000000000},"browser":{"date":1000000000000,"origin":999999900000}}`,
		`{"action_id":"ui_deadline_action_1","messageText":"name-1 APP redacted-clock"}`,
		`{"ts":"1000000000.123456","latest_reply":"0000000000.000000","event_time":1000000001,"bot_profile":{"updated":0}}`,
		`{"headers":{"x-slack-req-id":"opaque-1"}}`,
	} {
		if len(captureLeaks(s)) != 0 {
			t.Fatal("rejected placeholders")
		}
	}
}
