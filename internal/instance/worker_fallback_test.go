package instance

import (
	"strings"
	"testing"
)

func TestScopeWorkerFallback(t *testing.T) {
	config := func(scope string) []byte {
		return []byte(`{"owner":"x","trigger":"!go","idle":"1m","agent":"one","adapters":{"one":{},"two":{}},` +
			`"scopes":[{"key":"a","client":"chat"},{"key":"b","client":"chat"` + scope + `}]}`)
	}

	cfg, err := ParseConfig(config(""))
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range cfg.Scopes {
		if sc.Fallback != nil {
			t.Fatalf("scope %s without fallback has %+v", sc.Key, sc.Fallback)
		}
	}

	cfg, err = ParseConfig(config(`,"fallback":{"agent":" two ","model":" m2 ","effort":" low "}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scopes[0].Fallback != nil {
		t.Fatalf("scope a got scope b's fallback: %+v", cfg.Scopes[0].Fallback)
	}
	if fb := cfg.Scopes[1].Fallback; fb == nil || *fb != (WorkerFallback{Agent: "two", Model: "m2", Effort: "low"}) {
		t.Fatalf("fallback: %+v", fb)
	}

	cfg, err = ParseConfig(config(`,"fallback":{"agent":"two"}`))
	if err != nil {
		t.Fatal(err)
	}
	if fb := cfg.Scopes[1].Fallback; fb == nil || *fb != (WorkerFallback{Agent: "two"}) {
		t.Fatalf("agent-only fallback: %+v", fb)
	}

	for _, tc := range []struct{ fallback, key string }{
		{`{}`, `"scopes[1].fallback.agent"`},
		{`{"model":"m"}`, `"scopes[1].fallback.agent"`},
		{`{"agent":"  "}`, `"scopes[1].fallback.agent"`},
		{`{"agent":"missing"}`, `"scopes[1].fallback.agent"`},
		{`"two"`, `"scopes[1].fallback"`},
		{`["two"]`, `"scopes[1].fallback"`},
		{`true`, `"scopes[1].fallback"`},
		{`null`, `"scopes[1].fallback"`},
		{`{"agent":2}`, `"scopes[1].fallback.agent"`},
		{`{"agent":"two","model":["m"]}`, `"scopes[1].fallback.model"`},
		{`{"agent":"two","effort":{}}`, `"scopes[1].fallback.effort"`},
		{`{"agent":"two","other":1}`, `"scopes[1].fallback"`},
	} {
		_, err := ParseConfig(config(`,"fallback":` + tc.fallback))
		if err == nil || !strings.Contains(err.Error(), tc.key) || strings.Contains(err.Error(), "\n") {
			t.Errorf("fallback %s: %v", tc.fallback, err)
		}
	}
}
