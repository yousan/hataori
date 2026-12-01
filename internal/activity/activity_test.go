package activity

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestVisibleActivityProtection(t *testing.T) {
	got := JSON(json.RawMessage(`{"command":"echo hello","nested":{"access_token":"private-value","thinking":"hidden-value"},"stdout":"Authorization: Bearer abcdefghijklmnop\nhttps://u:p@example.com\nsk-abcdefghijklmnop"}`))
	for _, s := range []string{"private-value", "hidden-value", "abcdefghijklmnop", "u:p@"} {
		if strings.Contains(got, s) {
			t.Fatalf("leaked %q: %s", s, got)
		}
	}
	if !strings.Contains(got, "echo hello") {
		t.Fatal(got)
	}
	if JSON(json.RawMessage(`not json`)) != "[unreadable activity omitted]" {
		t.Fatal("raw invalid payload escaped")
	}
	for _, name := range []string{"login", "mcp__x__oauth_refresh", "get_credentials"} {
		if ToolAllowed(name) {
			t.Fatal(name)
		}
	}
	if !ToolAllowed("shell") {
		t.Fatal("ordinary tool refused")
	}
}

func TestActivityBound(t *testing.T) {
	got := Text(strings.Repeat("日本語", MaxEntry))
	if len(got) > MaxEntry || !utf8.ValidString(got) || !strings.HasSuffix(got, Marker) {
		t.Fatalf("unbounded/invalid output: %d", len(got))
	}
}

func TestSensitiveOperationsAreOmitted(t *testing.T) {
	for _, s := range []string{`{"command":"gh auth token"}`, `{"file_path":"/home/user/.env"}`, `{"command":"printenv"}`, `{"command":"cat /home/user/.codex/auth.json"}`, `{"env":{"ACCESS_TOKEN":"private"}}`, `{"path":"/home/user/.claude/projects/a/session.jsonl"}`} {
		if SafeArguments(json.RawMessage(s)) {
			t.Fatalf("sensitive operation accepted: %s", s)
		}
	}
	if !SafeArguments(json.RawMessage(`{"command":"go test ./internal/activity"}`)) {
		t.Fatal("ordinary command refused")
	}
}

func TestRecognizableCredentialContent(t *testing.T) {
	for _, s := range []string{`{"apiKey":"example-sensitive-value"}`, `AWS_SECRET_ACCESS_KEY=example-sensitive-value`, `-----BEGIN PRIVATE KEY-----
example-sensitive-value
-----END PRIVATE KEY-----`} {
		if strings.Contains(Text(s), "example-sensitive-value") {
			t.Fatalf("credential leaked: %s", Text(s))
		}
	}
	for _, name := range []string{"hataori/read_thread", "mcp__hataori__read_chat", "hataori/list_threads"} {
		if ToolAllowed(name) {
			t.Fatal("cross-session content reader exported")
		}
	}
}
