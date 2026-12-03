package instance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agentupdate"
)

const updateConfigBase = `"owner":"private-owner","trigger":"!go","idle":"1m"`

func TestAgentUpdateExternalCommandsRemainUnchanged(t *testing.T) {
	for _, section := range []string{`{}`, `null`, `{ "command" : "custom-wrapper" }`, `{"command":"/opt/agent/versions/pinned/cli","other":"private-value"}`, `{"command":"one","Command":"two"}`} {
		cfg, err := ParseConfig([]byte("{" + updateConfigBase + `,"adapters":{"one":` + section + `}}`))
		if err != nil {
			t.Fatal(err)
		}
		if string(cfg.Adapters["one"]) != section {
			t.Fatalf("external section changed: %s", cfg.Adapters["one"])
		}
		if cfg.AgentUpdates != agentupdate.DefaultPolicy() || cfg.AgentInstallations["one"] != agentupdate.DefaultAdapterPolicy() || cfg.AgentUpdates.Automatic(cfg.AgentInstallations["one"]) {
			t.Fatal("existing configuration opted into managed updates")
		}
	}
}

func TestAgentUpdateCommonSettingsAreRemovedBeforeFactory(t *testing.T) {
	cfg, err := ParseConfig([]byte("{" + updateConfigBase + `,"agent_updates":{"enabled":false,"check_interval":" 48h "},"adapters":{"one":{"installation":" external ","auto_update":false,"command":"custom-wrapper","model":"model","effort":"high"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentUpdates.Enabled || cfg.AgentUpdates.CheckInterval != 48*time.Hour || cfg.AgentInstallations["one"].AutoUpdate || cfg.AgentInstallations["one"].Installation != agentupdate.External {
		t.Fatal("operator settings were not retained")
	}
	var settings struct {
		Command string `json:"command"`
	}
	dec := json.NewDecoder(bytes.NewReader(cfg.Adapters["one"]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&settings); err != nil || settings.Command != "custom-wrapper" {
		t.Fatalf("strict adapter settings: %+v, %v", settings, err)
	}
	if cfg.AgentDefaults["one"] != (AgentDefaults{Model: "model", Effort: "high"}) {
		t.Fatal("unrelated common defaults changed")
	}
}

// Test the prepared parsing seam independently of the public startup refusal.
// Managed mode cannot become runnable until the immutable launch path lands.
func TestAgentUpdateParsedPolicyPrecedence(t *testing.T) {
	for _, global := range []bool{false, true} {
		for _, local := range []bool{false, true} {
			sections := map[string][]byte{
				"one":      []byte(fmt.Sprintf(`{"installation":"managed","auto_update":%t}`, local)),
				"two":      []byte(`{"installation":"managed"}`),
				"external": []byte(`{"auto_update":true}`),
			}
			p, adapters, err := agentUpdateConfig(json.RawMessage(fmt.Sprintf(`{"enabled":%t}`, global)), sections)
			if err != nil {
				t.Fatal(err)
			}
			if p.Automatic(adapters["one"]) != (global && local) || p.Automatic(adapters["two"]) != global || p.Automatic(adapters["external"]) {
				t.Fatalf("wrong precedence: global=%v local=%v", global, local)
			}
			if adapters["one"].Installation != agentupdate.Managed || string(sections["one"]) != `{}` {
				t.Fatal("disable changed installation selection or leaked common keys")
			}
		}
	}
}

func TestAgentUpdateManagedRefusesBeforeExternalFallback(t *testing.T) {
	for _, global := range []bool{false, true} {
		for _, local := range []bool{false, true} {
			data := fmt.Sprintf(`{%s,"agent_updates":{"enabled":%t},"adapters":{"one":{"installation":"managed","auto_update":%t}}}`, updateConfigBase, global, local)
			cfg, err := ParseConfig([]byte(data))
			if cfg != nil || err == nil || !strings.Contains(err.Error(), `"adapters.one.installation"`) || !strings.Contains(err.Error(), "not supported") {
				t.Fatalf("managed selection could reach an external factory: %v", err)
			}
		}
	}
}

func TestAgentUpdateManagedCommandConflict(t *testing.T) {
	for _, key := range []string{"command", "Command", "COMMAND", "cOmMaNd"} {
		for _, value := range []string{`"custom-wrapper"`, `""`, `null`} {
			sections := map[string][]byte{"one": []byte(`{"installation":"managed","` + key + `":` + value + `}`)}
			_, _, err := agentUpdateConfig(nil, sections)
			if err == nil || !strings.Contains(err.Error(), "cannot be combined with command") {
				t.Fatalf("managed command conflict %s=%s: %v", key, value, err)
			}
		}
	}
}

func TestAgentUpdateRefusesReorderingExternalSettings(t *testing.T) {
	for _, section := range []string{
		`{"command":"one","Command":"two","auto_update":false}`,
		`{"Command":"two","command":"one","installation":"external"}`,
		`{"pass_env":[],"PASS_ENV":["PRIVATE"],"auto_update":true}`,
	} {
		_, err := ParseConfig([]byte("{" + updateConfigBase + `,"adapters":{"one":` + section + `}}`))
		if err == nil || !strings.Contains(err.Error(), "ambiguous case-variant") {
			t.Fatalf("could reorder external settings: %s: %v", section, err)
		}
	}
}

// Normalized configuration policy: a trailing null does not overwrite a
// previously decoded string. Collapsing duplicate keys would change the command
// or permissions that a strict adapter factory receives.
func TestAgentUpdateRefusesCollapsingExternalSettings(t *testing.T) {
	for _, field := range []string{"command", "sandbox", "approval_policy"} {
		t.Run(field, func(t *testing.T) {
			section := `{"` + field + `":"private-value","` + field + `":null}`
			cfg, err := ParseConfig([]byte("{" + updateConfigBase + `,"adapters":{"one":` + section + `}}`))
			if err != nil {
				t.Fatal(err)
			}
			var settings struct {
				Command        string `json:"command"`
				Sandbox        string `json:"sandbox"`
				ApprovalPolicy string `json:"approval_policy"`
			}
			dec := json.NewDecoder(bytes.NewReader(cfg.Adapters["one"]))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&settings); err != nil {
				t.Fatal(err)
			}
			if settings.Command+settings.Sandbox+settings.ApprovalPolicy != "private-value" {
				t.Fatal("legacy duplicate/null string semantics changed")
			}
			for _, policy := range []string{`"auto_update":false`, `"installation":"external"`} {
				updated := strings.TrimSuffix(section, "}") + "," + policy + "}"
				cfg, err := ParseConfig([]byte("{" + updateConfigBase + `,"adapters":{"one":` + updated + `}}`))
				if cfg != nil || err == nil {
					t.Fatalf("policy extraction could collapse existing settings: %s", updated)
				}
				if !strings.Contains(err.Error(), `"adapters.one"`) || !strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "private-value") {
					t.Fatalf("refusal must name the section without its values: %v", err)
				}
			}
		})
	}
}

func TestAgentUpdateConfigRefusals(t *testing.T) {
	tests := []struct{ extra, key string }{
		{`"agent_updates":[]`, "agent_updates"},
		{`"agent_updates":null`, "agent_updates"},
		{`"agent_updates":{"unknown":"private-value"}`, "agent_updates.unknown"},
		{`"adapters":{"one":{"installation":"private-value"}}`, "adapters.one.installation"},
		{`"adapters":{"one":{"installation":false}}`, "adapters.one.installation"},
		{`"adapters":{"one":{"installation":null}}`, "adapters.one.installation"},
		{`"adapters":{"one":{"Installation":"external"}}`, "adapters.one.installation"},
		{`"adapters":{"one":{"Auto_Update":false}}`, "adapters.one.auto_update"},
		{`"adapters":{"one":{"installation":"managed","command":"private-value"}}`, "adapters.one.installation"},
		{`"adapters":{"one":{"installation":"managed","command":""}}`, "adapters.one.installation"},
		{`"adapters":{"one":[]}`, "adapters.one"},
	}
	for _, value := range []string{`"private-value"`, `0`, `[]`, `{}`, `null`} {
		tests = append(tests,
			struct{ extra, key string }{`"agent_updates":{"enabled":` + value + `}`, "agent_updates.enabled"},
			struct{ extra, key string }{`"adapters":{"one":{"auto_update":` + value + `}}`, "adapters.one.auto_update"},
		)
	}
	for _, value := range []string{`""`, `"private-value"`, `"0s"`, `"-1h"`, `"59m59s"`, `"168h1s"`, `"99999999999999999h"`, `24`, `false`, `[]`, `{}`, `null`} {
		tests = append(tests, struct{ extra, key string }{`"agent_updates":{"check_interval":` + value + `}`, "agent_updates.check_interval"})
	}
	for _, tc := range tests {
		t.Run(tc.extra, func(t *testing.T) {
			_, err := ParseConfig([]byte("{" + updateConfigBase + "," + tc.extra + "}"))
			if err == nil {
				t.Fatal("invalid policy accepted")
			}
			msg := err.Error()
			if !strings.Contains(msg, fmt.Sprintf("%q", tc.key)) || strings.ContainsAny(msg, "\r\n") || strings.Contains(msg, "private-value") || strings.Contains(msg, "private-owner") {
				t.Fatalf("error must name the key without config values: %s", msg)
			}
		})
	}
}
