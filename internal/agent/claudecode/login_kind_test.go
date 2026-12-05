package claudecode

import (
	"context"
	"os"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestSubscriptionLoginCaptures(t *testing.T) {
	for name, want := range map[string]bool{"subscription": false, "api-key": true, "bedrock": true, "vertex": true, "foundry": true} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/2.1.335/auth-status/" + name + ".json")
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
	for _, name := range []string{"subscription", "api-key", "bedrock", "vertex", "foundry"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/2.1.335/auth-status/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			path, _ := fakeCLI(t, string(b))
			a := newAdapter(t, `{"command":"`+path+`"}`)
			h, err := a.Probe(context.Background(), agent.Spec{})
			if err != nil || h.SharedLogin != (name != "subscription") {
				t.Fatalf("health=%+v err=%v", h, err)
			}
		})
	}
}
