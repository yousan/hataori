package report

import (
	"strings"
	"testing"
)

func TestBuildLabelAllowlist(t *testing.T) {
	for _, v := range []string{"dev", "1.2", "v1.2.3", "123.456.789.123", "main-3e04feb177d6", "fix-1406-0123456789ab"} {
		if !validBuildLabel(v) {
			t.Errorf("rejected build label %q", v)
		}
	}
	for _, v := range []string{
		"", "main", "private-text", "1", "1.2.3-rc1", "main-3e04feb177d", "main-3e04feb177d67",
		"main-3E04FEB177D6", "main-3e04feb177dg", "feature/private-3e04feb177d6",
		"private.example-3e04feb177d6", "person@example-3e04feb177d6", "https://example-3e04feb177d6",
		"[private](url)-3e04feb177d6", "main-3e04feb177d6\n", "\nmain-3e04feb177d6",
		" main-3e04feb177d6", "main-3e04feb177d6 private", "日本語-3e04feb177d6",
		strings.Repeat("a", 65) + "-3e04feb177d6", "1000.2.3",
	} {
		if validBuildLabel(v) {
			t.Errorf("accepted untrusted build text %q", v)
		}
	}
}
