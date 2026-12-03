package instance

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestLocalDashboardPlanChangesNothingAndPreservesOpaqueConfig(t *testing.T) {
	for index, dashboard := range []string{"", `,"dashboard": { "web": {"listen":"127.0.0.1:9443","url":"https://dashboard.example","proxy":"127.0.0.1"} }`} {
		data := []byte(strings.TrimSuffix(validConfig, "}") + dashboard + "}\n")
		before := bytes.Clone(data)
		if _, err := ParseConfig(data); err != nil {
			t.Fatalf("fixture %d: %v", index, err)
		}
		plan, err := PlanLocalDashboard(data, "127.0.0.1:7466")
		if err != nil || !plan.Change || !bytes.Equal(data, before) {
			t.Fatalf("planning changed input or failed: %v", err)
		}
		again, err := PlanLocalDashboard(data, "127.0.0.1:7466")
		if err != nil || again != plan {
			t.Fatal("same intent did not retain its exact version")
		}
		out, err := RenderLocalDashboard(data, plan)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := ParseConfig(out)
		if err != nil || cfg.Dashboard == nil || cfg.Dashboard.Local == nil || cfg.Dashboard.Local.Listen != plan.Listen {
			t.Fatal("rendered configuration lacks explicit loopback listener")
		}
		original, _, _ := setupObject(data)
		changed, _, _ := setupObject(out)
		for key, field := range original {
			if key != "dashboard" && !bytes.Equal(field.raw, changed[key].raw) {
				t.Errorf("unrelated field %q changed", key)
			}
		}
		if bytes.Contains(data, []byte(`"web"`)) {
			x, _, _ := setupObject(original["dashboard"].raw)
			y, _, _ := setupObject(changed["dashboard"].raw)
			if !bytes.Equal(x["web"].raw, y["web"].raw) {
				t.Fatal("existing web configuration changed")
			}
		}
		if !bytes.Equal(data, before) {
			t.Fatal("rendering overwrote input")
		}
		encoded, _ := json.Marshal(plan)
		for _, private := range []string{"owner-1", "hook-1", "anything", "dashboard.example", "signin", "token"} {
			if bytes.Contains(encoded, []byte(private)) {
				t.Fatal("plan persisted source configuration or bearer material")
			}
		}
	}
}

func TestLocalDashboardPlanRefusesStaleOrEditedIntent(t *testing.T) {
	data := []byte(validConfig)
	plan, err := PlanLocalDashboard(data, "127.0.0.1:7466")
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*LocalDashboardPlan){
		func(p *LocalDashboardPlan) { p.Version = "stale" },
		func(p *LocalDashboardPlan) { p.BaseVersion = "stale" },
		func(p *LocalDashboardPlan) { p.Listen = "127.0.0.1:9000" },
		func(p *LocalDashboardPlan) { p.Change = false },
	} {
		edited := plan
		edit(&edited)
		if out, err := RenderLocalDashboard(data, edited); !errors.Is(err, ErrLocalSetupConflict) || out != nil {
			t.Fatal("edited plan was rendered")
		}
	}
	changed := append(bytes.Clone(data), '\n')
	before := bytes.Clone(changed)
	if out, err := RenderLocalDashboard(changed, plan); !errors.Is(err, ErrLocalSetupConflict) || out != nil || !bytes.Equal(changed, before) {
		t.Fatal("conflicting configuration was overwritten")
	}
}

func TestLocalDashboardPlanNeverChangesAnExistingPortOrLegacyWeb(t *testing.T) {
	for _, dashboard := range []string{
		`{"listen":"127.0.0.1:9000"}`,
		`{"listen":"0.0.0.0:7466"}`,
		`{"listen":"127.0.0.1:9443","url":"https://dashboard.example","proxy":"127.0.0.1"}`,
	} {
		data := []byte(strings.TrimSuffix(validConfig, "}") + `,"dashboard":` + dashboard + "}")
		before := bytes.Clone(data)
		if _, err := PlanLocalDashboard(data, "127.0.0.1:7466"); !errors.Is(err, ErrLocalSetupConflict) || !bytes.Equal(before, data) {
			t.Fatal("existing listener was silently replaced")
		}
	}
	data := []byte(strings.TrimSuffix(validConfig, "}") + `,"dashboard":{"listen":"127.0.0.1:9000"}}`)
	plan, err := PlanLocalDashboard(data, "127.0.0.1:9000")
	if err != nil || plan.Change {
		t.Fatal("existing loopback address not preserved")
	}
	out, err := RenderLocalDashboard(data, plan)
	if err != nil || !bytes.Equal(out, data) {
		t.Fatal("already configured listener was rewritten")
	}
}

func TestLocalDashboardPlanRefusesNonLoopbackAndAmbiguousConfiguration(t *testing.T) {
	for _, listen := range []string{"", ":7466", "0.0.0.0:7466", "[::]:7466", "192.0.2.1:7466", "fixture.example:7466", "127.0.0.1:65536", " 127.0.0.1:7466"} {
		if _, err := PlanLocalDashboard([]byte(validConfig), listen); !errors.Is(err, ErrLocalSetupInvalid) {
			t.Errorf("unsafe address accepted: %q", listen)
		}
	}
	for _, data := range []string{
		`{"owner":"private-sentinel",`,
		strings.TrimSuffix(validConfig, "}") + `,"dashboard":null}`,
		strings.TrimSuffix(validConfig, "}") + `,"dashboard":{},"dashboard":{}}`,
		strings.TrimSuffix(validConfig, "}") + `,"dashboard":{"listen":"127.0.0.1:7466","listen":"127.0.0.1:9000"}}`,
	} {
		if _, err := PlanLocalDashboard([]byte(data), "127.0.0.1:7466"); !errors.Is(err, ErrLocalSetupInvalid) || strings.Contains(err.Error(), "private-sentinel") {
			t.Fatal("ambiguous config accepted or private error echoed")
		}
	}
}
