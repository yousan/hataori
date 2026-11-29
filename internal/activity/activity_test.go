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
