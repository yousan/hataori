package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestSubscriptionLoginCaptures(t *testing.T) {
	for name, want := range map[string]bool{"subscription": false, "api-key": true} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/0.163.0/login-status/" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			if got := SharedLogin(b); got != want {
				t.Fatalf("SharedLogin=%v, want %v", got, want)
			}
		})
	}
	for _, s := range []string{"", "unknown", "{", "{}", `{"loggedIn":true,"authMethod":"new","apiProvider":"firstParty"}`, `{"loggedIn":true,"authMethod":"api_key","apiProvider":"new"}`, "Logged in using an API key\nLogged in using ChatGPT"} {
		if SharedLogin([]byte(s)) {
			t.Fatalf("unknown status granted: %q", s)
		}
	}
}

func TestSubscriptionProbeCarriesBillingEvidence(t *testing.T) {
	for _, name := range []string{"subscription", "api-key"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/0.163.0/login-status/" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "probe")
			script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'codex-cli 0.163.0'; else cat >&2 <<'STATUS'\n" + string(b) + "STATUS\nfi\n"
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			a := &Adapter{command: path, environ: func() []string { return []string{"PATH=/usr/bin:/bin"} }}
			h, err := a.Probe(context.Background(), agent.Spec{})
			if err != nil || h.SharedLogin != (name == "api-key") {
				t.Fatalf("health=%+v err=%v", h, err)
			}
		})
	}
}
