package instance

import (
	"strings"
	"testing"
)

func fallbackConfig(supervisor string) []byte {
	return []byte(`{"owner":"o","trigger":"!go","idle":"1m","agent":"main",` +
		`"adapters":{"main":{},"alternate":{},"worker":{}},"scopes":[` +
		`{"key":"c","client":"chat","agent":"worker","supervisor":` + supervisor + `},` +
		`{"key":"other","client":"chat","supervisor":{}}]}`)
}

func TestSupervisorFallbackIsExplicitAndScopeLocal(t *testing.T) {
	c, err := ParseConfig(fallbackConfig(`{"fallback":{"agent":" alternate ","model":" selected ","effort":" high "}}`))
	if err != nil {
		t.Fatal(err)
	}
	f := c.Scopes[0].Supervisor.Fallback
	if f == nil || *f != (SupervisorFallback{Agent: "alternate", Model: "selected", Effort: "high"}) {
		t.Fatalf("fallback = %+v", f)
	}
	if c.Scopes[1].Supervisor.Fallback != nil || c.Scopes[0].Agent != "worker" || c.Agent != "main" {
		t.Fatal("fallback changed another scope or ordinary worker selection")
	}
	c, err = ParseConfig(fallbackConfig(`{}`))
	if err != nil || c.Scopes[0].Supervisor.Fallback != nil {
		t.Fatalf("absent fallback: %+v, %v", c, err)
	}
	// The main supervisor follows the instance default, not the worker's.
	c, err = ParseConfig(fallbackConfig(`{"fallback":{"agent":"worker"}}`))
	if err != nil || c.Scopes[0].Supervisor.Fallback.Agent != "worker" {
		t.Fatalf("explicit worker adapter as fallback: %+v, %v", c, err)
	}
}

func TestSupervisorFallbackRefusesInvalidSelection(t *testing.T) {
	for _, section := range []string{
		`{"fallback":{}}`,
		`{"fallback":{"agent":" "}}`,
		`{"fallback":{"agent":"../alternate"}}`,
		`{"fallback":{"agent":"missing"}}`,
		`{"fallback":{"agent":"main"}}`,
		`{"agent":"alternate","fallback":{"agent":"alternate"}}`,
	} {
		t.Run(section, func(t *testing.T) {
			_, err := ParseConfig(fallbackConfig(section))
			if err == nil || !strings.Contains(err.Error(), `"scopes[0].supervisor.fallback.agent"`) {
				t.Fatalf("invalid fallback accepted or wrong diagnostic: %v", err)
			}
		})
	}
	for _, section := range []string{
		`{"fallback":null}`,
		`{"fallback":true}`,
		`{"fallback":"alternate"}`,
		`{"fallback":[]}`,
		`{"fallback":{"agent":42}}`,
		`{"fallback":{"agent":"alternate","model":42}}`,
		`{"fallback":{"agent":"alternate","effort":true}}`,
		`{"fallback":{"agent":"alternate","automatic":true}}`,
	} {
		if _, err := ParseConfig(fallbackConfig(section)); err == nil {
			t.Errorf("accepted malformed fallback %s", section)
		}
	}
}
