package instance

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agentupdate"
)

// Synthetic marker: it must never appear in a refusal.
const updateKeysSecret = "SYNTHETIC-SECRET-7f3a"

// Map decoding keeps only the last value of a repeated name, so each pair is
// tried in both orders: whichever value would win, the policy is refused.
func TestAgentUpdateRefusesDuplicatePolicyKeys(t *testing.T) {
	tests := []struct {
		extra, key, reason string
	}{
		{`"agent_updates":{"enabled":true,"enabled":false}`, "agent_updates.enabled", "duplicate"},
		{`"agent_updates":{"enabled":false,"enabled":true}`, "agent_updates.enabled", "duplicate"},
		{`"agent_updates":{"enabled":false,"\u0065nabled":true}`, "agent_updates.enabled", "duplicate"},
		{`"agent_updates":{"\u0065nabled":true,"enabled":false}`, "agent_updates.enabled", "duplicate"},
		{`"agent_updates":{"check_interval":"1h","check_interval":"168h"}`, "agent_updates.check_interval", "duplicate"},
		{`"agent_updates":{"check_interval":"168h","check_\u0069nterval":"1h"}`, "agent_updates.check_interval", "duplicate"},
		{`"agent_updates":{"enabled":true,"Enabled":false}`, "agent_updates.enabled", "lowercase"},
		{`"agent_updates":{"ENABLED":false,"enabled":true}`, "agent_updates.enabled", "lowercase"},
		{`"agent_updates":{"Check_Interval":"1h","check_interval":"2h"}`, "agent_updates.check_interval", "lowercase"},

		{`"adapters":{"one":{"command":"` + updateKeysSecret + `","installation":"external","installation":"managed"}}`, "adapters.one.installation", "duplicate"},
		{`"adapters":{"one":{"command":"` + updateKeysSecret + `","installation":"managed","installation":"external"}}`, "adapters.one.installation", "duplicate"},
		{`"adapters":{"one":{"installation":"external","\u0069nstallation":"managed"}}`, "adapters.one.installation", "duplicate"},
		{`"adapters":{"one":{"\u0069nstallation":"managed","installation":"external"}}`, "adapters.one.installation", "duplicate"},
		{`"adapters":{"one":{"auto_update":true,"auto_update":false,"model":"` + updateKeysSecret + `"}}`, "adapters.one.auto_update", "duplicate"},
		{`"adapters":{"one":{"auto_update":false,"auto_update":true,"model":"` + updateKeysSecret + `"}}`, "adapters.one.auto_update", "duplicate"},
		{`"adapters":{"one":{"auto_update":false,"auto\u005fupdate":true}}`, "adapters.one.auto_update", "duplicate"},
		{`"adapters":{"one":{"installation":"external","Installation":"managed"}}`, "adapters.one.installation", "lowercase"},
		{`"adapters":{"one":{"Installation":"managed","installation":"external"}}`, "adapters.one.installation", "lowercase"},
		{`"adapters":{"one":{"auto_update":true,"AUTO_UPDATE":false}}`, "adapters.one.auto_update", "lowercase"},
	}
	for _, tc := range tests {
		t.Run(tc.extra, func(t *testing.T) {
			data := "{" + updateConfigBase + "," + tc.extra + "}"
			cfg, err := ParseConfig([]byte(data))
			if cfg != nil || err == nil {
				t.Fatal("ambiguous policy accepted")
			}
			msg := err.Error()
			if !strings.Contains(msg, `"`+tc.key+`"`) || !strings.Contains(msg, tc.reason) {
				t.Fatalf("refusal must name %s as %s: %s", tc.key, tc.reason, msg)
			}
			if strings.Contains(msg, updateKeysSecret) || strings.Contains(msg, "private-owner") || strings.Contains(msg, "managed\"") || strings.ContainsAny(msg, "\r\n") {
				t.Fatalf("refusal echoed a value: %s", msg)
			}
		})
	}
}

// The parser seam alone, so a managed value cannot be refused for being
// managed instead of for being duplicated.
func TestAgentUpdateConfigRefusesDuplicateBeforeExtraction(t *testing.T) {
	for _, section := range []string{
		`{"installation":"managed","installation":"external"}`,
		`{"installation":"external","installation":"managed"}`,
		`{"installation":"external","installation":"external"}`,
		`{"auto_update":true,"auto_update":true}`,
	} {
		sections := map[string][]byte{"one": []byte(section)}
		_, _, err := agentUpdateConfig(nil, sections)
		if err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("%s: %v", section, err)
		}
		if string(sections["one"]) != section {
			t.Fatalf("refused section was rewritten: %s", sections["one"])
		}
	}
	for _, global := range []string{`{"enabled":true,"enabled":false}`, `{"enabled":false,"\u0065nabled":true}`} {
		if _, _, err := agentUpdateConfig(json.RawMessage(global), nil); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("%s: %v", global, err)
		}
	}
}

func TestAgentUpdateSingleKeysRemainCompatible(t *testing.T) {
	cfg, err := ParseConfig([]byte("{" + updateConfigBase + `,"agent_updates":{"enabled":false,"check_interval":"2h"},"adapters":{"one":{"installation":"external","auto_update":false,"command":"` + updateKeysSecret + `"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentUpdates.Enabled || cfg.AgentInstallations["one"].AutoUpdate || cfg.AgentInstallations["one"].Installation != agentupdate.External {
		t.Fatal("explicit disables were not retained")
	}
	if string(cfg.Adapters["one"]) != `{"command":"`+updateKeysSecret+`"}` {
		t.Fatalf("legacy command changed: %s", cfg.Adapters["one"])
	}

	// An escaped name used once is the same single setting.
	if _, _, err := agentUpdateConfig(json.RawMessage(`{"\u0065nabled":false}`), nil); err != nil {
		t.Fatal(err)
	}

	// Without policy keys the section is not touched: duplicates of
	// unrelated settings stay the adapter factory's concern.
	section := `{"command":"one","command":null,"Command":"two"}`
	cfg, err = ParseConfig([]byte("{" + updateConfigBase + `,"adapters":{"one":` + section + `}}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.Adapters["one"]) != section || cfg.AgentInstallations["one"] != agentupdate.DefaultAdapterPolicy() {
		t.Fatal("unrelated adapter settings changed")
	}

	// A single managed selection is still refused; nothing starts.
	if _, err := ParseConfig([]byte("{" + updateConfigBase + `,"adapters":{"one":{"installation":"managed"}}}`)); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("managed activation not refused: %v", err)
	}
}
