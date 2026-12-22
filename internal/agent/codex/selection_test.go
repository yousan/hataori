package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestSelectionOrdinaryMatchesRetainedCapture(t *testing.T) {
	lines := replay(t, "start")
	spec, options, _ := fixture(t, lines)
	a := &Adapter{sandbox: options.Sandbox, approvalPolicy: options.ApprovalPolicy}
	request := agent.SelectionRequest{Mode: agent.SelectionOrdinary, Selection: agent.Selection{Model: spec.Model, Effort: spec.Effort}, Version: "0.163.0", Platform: "linux"}
	got := agent.ValidateSelection(a, request)
	if got.State != agent.SelectionSupported || got.Selection != request.Selection {
		t.Fatalf("captured ordinary launch not admitted: %+v", got)
	}
	var confirmed bool
	for _, line := range lines {
		if line.Dir != "recv" {
			continue
		}
		var reply struct {
			Result struct {
				Model  string `json:"model"`
				Effort string `json:"reasoningEffort"`
			} `json:"result"`
		}
		if err := json.Unmarshal(line.Msg, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Result.Model == got.Selection.Model && reply.Result.Effort == got.Selection.Effort {
			confirmed = true
		}
	}
	if !confirmed {
		t.Fatal("ordinary capability lacks a matching captured response")
	}
	for _, mutate := range []func(*agent.SelectionRequest){
		func(r *agent.SelectionRequest) { r.Mode = agent.SelectionExisting },
		func(r *agent.SelectionRequest) { r.Version = "0.164.0" },
		func(r *agent.SelectionRequest) { r.Platform = "darwin" },
		func(r *agent.SelectionRequest) { r.Selection.Model = "gpt-6-astra" },
		func(r *agent.SelectionRequest) { r.Selection.Effort = "high" },
		func(r *agent.SelectionRequest) { r.Selection.Model = "" },
	} {
		changed := request
		mutate(&changed)
		if got := agent.ValidateSelection(a, changed); got.State != agent.SelectionUnknown || got.Selection != (agent.Selection{}) {
			t.Fatalf("uncaptured ordinary/existing capability claimed: %+v -> %+v", changed, got)
		}
	}
	a.sandbox = "danger-full-access"
	if got := agent.ValidateSelection(a, request); got.State != agent.SelectionUnknown {
		t.Fatalf("ordinary capture widened to another launch configuration: %+v", got)
	}
}

func TestSelectionConfinedReusesAdmissionWithoutWidening(t *testing.T) {
	a := &Adapter{}
	for _, model := range []string{"gpt-6-luna", "gpt-6-astra", "alias", ""} {
		for _, effort := range []string{"", "low", "medium", "high", "xhigh", "max", "ultra", "unknown"} {
			request := agent.SelectionRequest{Mode: agent.SelectionConfined, Selection: agent.Selection{Model: model, Effort: effort}, Version: strings.TrimPrefix(confinedVersion, "codex-cli "), Platform: "linux"}
			_, err := confinedModelCatalog(model, effort)
			got := agent.ValidateSelection(a, request)
			if (got.State == agent.SelectionSupported) != (err == nil) {
				t.Fatalf("selection disagrees with confined admission: %+v -> %+v, %v", request, got, err)
			}
			if err == nil && (got.Selection.Model != model || effort != "" && got.Selection.Effort != effort || effort == "" && got.Selection.Effort != "medium") {
				t.Fatalf("selection substituted a value: %+v", got)
			}
		}
	}
	old := agent.SelectionRequest{Mode: agent.SelectionConfined, Selection: agent.Selection{Model: "gpt-6-luna", Effort: "low"}, Version: "0.163.0", Platform: "linux"}
	if got := agent.ValidateSelection(a, old); got.State != agent.SelectionUnknown {
		t.Fatalf("confined selection admitted for a version other than the verified one: %+v", got)
	}
}
