package codex

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestConfinedAstraCapturedStartAndFreshResume(t *testing.T) {
	testConfinedCapturedStartAndResume(t, "testdata/0.163.0/supervisor_astra_actual_incomplete", "gpt-6-astra")
}

func TestConfinedCurrentCapturedStartAndFreshResume(t *testing.T) {
	for _, model := range []string{confinedModel, "gpt-6-astra"} {
		t.Run(model, func(t *testing.T) {
			name := "supervisor_luna_actual"
			if model == "gpt-6-astra" {
				name = "supervisor_astra_actual"
			}
			testConfinedCapturedStartAndResume(t, "testdata/0.173.0/"+name, model)
		})
	}
}

func testConfinedCapturedStartAndResume(t *testing.T, capture, model string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(capture, "handshake-responses.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	responses := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(responses) < 2 {
		t.Fatal("missing actual initial and fresh-process resume responses")
	}
	state := t.TempDir()
	os.Mkdir(filepath.Join(state, confinedHome), 0700)
	os.WriteFile(filepath.Join(state, confinedInstructions), []byte(confinedInstructionsHeader+"trusted current instructions"), 0600)
	a, _ := New(nil)
	for index, line := range responses {
		var response struct {
			Result result `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &response); err != nil || response.Result.Thread == nil {
			t.Fatal("invalid captured handshake", err)
		}
		spec := agent.Spec{Model: model, Effort: "low", StateDir: state, Confine: &agent.Confinement{}}
		if index > 0 {
			spec.ResumeID = response.Result.Thread.ID
		}
		codec := a.NewCodec(spec)
		opened := codec.Open()
		request := parse(t, opened.Write[2])
		if index > 0 && request.Method != "thread/resume" {
			t.Fatal("not a fresh process resume")
		}
		if request.Params["model"] != spec.Model || request.Params["config"].(map[string]any)["model_reasoning_effort"] != spec.Effort {
			t.Fatal("fresh start/resume omitted configured model or effort", request)
		}
		codec.Input(agent.Input{ID: "next", Text: "fixture"})
		actions := codec.Decode(agent.Output, []byte(line))
		if len(actions.Events) != 0 || len(actions.Write) != 1 || parse(t, actions.Write[0]).Method != "thread/inject_items" {
			t.Fatal("actual selection did not wait for trusted instructions", actions)
		}
		ready := codec.Decode(agent.Output, instructionAck(t, parse(t, actions.Write[0]).ID))
		if len(ready.Events) != 1 || ready.Events[0].Kind != agent.SessionReady || ready.Events[0].Model != spec.Model || ready.Events[0].Effort != spec.Effort {
			t.Fatal("actual selection was not honored", ready)
		}
		if len(ready.Write) != 1 || parse(t, ready.Write[0]).Params["effort"] != spec.Effort {
			t.Fatal("following turn lost configured effort", ready)
		}
		if environments, ok := parse(t, ready.Write[0]).Params["environments"].([]any); !ok || len(environments) != 0 {
			t.Fatal("following turn lost empty native environments")
		}
	}
}

func TestConfinedConfiguredModelAndEffort(t *testing.T) {
	for _, model := range []string{confinedModel, "gpt-6-astra"} {
		for _, effort := range []string{"", "low", "medium", "high", "xhigh", "max", "ultra"} {
			t.Run(model+"/"+effort, func(t *testing.T) {
				data, err := confinedModelCatalog(model, effort)
				if model == confinedModel && effort == "ultra" {
					if err == nil {
						t.Fatal("Luna accepted an unsupported effort")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if model == confinedModel && !bytes.Equal(data, confinedCatalog) {
					t.Fatal("existing Luna catalog changed")
				}
				state := t.TempDir()
				if err := os.Mkdir(filepath.Join(state, confinedHome), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(state, confinedInstructions), []byte(confinedInstructionsHeader+"fixture instructions"), 0600); err != nil {
					t.Fatal(err)
				}
				a, _ := New(nil)
				for _, resume := range []string{"", "fixture-native-session"} {
					spec := agent.Spec{Model: model, Effort: effort, StateDir: state, ResumeID: resume, Confine: &agent.Confinement{}}
					opened := a.NewCodec(spec).Open()
					if len(opened.Write) < 3 {
						t.Fatal("verified model failed startup", opened)
					}
					request := parse(t, opened.Write[2])
					config := request.Params["config"].(map[string]any)
					if request.Params["model"] != model || effort != "" && config["model_reasoning_effort"] != effort {
						t.Fatal("start/resume lost configured model or effort", request)
					}
					if request.Params["sandbox"] != "read-only" || request.Params["approvalPolicy"] != "never" || config["features.stable_environment_tools"] != false {
						t.Fatal("model selection weakened confinement", request)
					}
				}
			})
		}
	}
}

func TestConfinedUnsupportedSelectionCannotRecover(t *testing.T) {
	state := t.TempDir()
	os.Mkdir(filepath.Join(state, confinedHome), 0700)
	os.WriteFile(filepath.Join(state, confinedInstructions), []byte(confinedInstructionsHeader+"valid trusted instructions"), 0600)
	a, _ := New(nil)
	for _, selection := range [][2]string{{"unknown", "low"}, {"", "low"}, {"gpt-6-astra", "none"}, {"gpt-6-astra", "minimal"}, {"gpt-6-astra", "HIGH"}, {"gpt-6-astra", " high "}, {confinedModel, "ultra"}} {
		spec := agent.Spec{Model: selection[0], Effort: selection[1], StateDir: state, Confine: &agent.Confinement{}}
		if l, err := a.Launch(spec); err == nil || l.Confined {
			t.Fatal("unsupported selection launched", selection)
		}
		opened := a.NewCodec(spec).Open()
		if len(opened.Write) != 0 || len(opened.Events) != 1 || opened.Events[0].Reason != agent.BlockedAtStart {
			t.Fatal("unsupported selection started with valid instructions", selection, opened)
		}
		// Recovery reconstructs the codec without invoking Launch or Open.
		recovered := a.NewCodec(spec).Decode(agent.Output, instructionAck(t, 4))
		if len(recovered.Write) != 0 || len(recovered.Events) != 1 || recovered.Events[0].Reason != agent.BlockedAtStart {
			t.Fatal("unsupported selection recovered", selection, recovered)
		}
		// Ordinary workers keep the existing model/effort path and defaults.
		spec.Confine = nil
		spec.Dir = state
		if l, err := a.Launch(spec); err != nil || l.Confined || len(l.Files) != 0 {
			t.Fatal("ordinary worker changed", l, err)
		}
		if len(a.NewCodec(spec).Open().Write) < 3 {
			t.Fatal("ordinary worker refused")
		}
	}
}

func TestConfinedAstraCatalogMatchesCapture(t *testing.T) {
	data, err := os.ReadFile("testdata/0.163.0/supervisor_astra_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var source, embedded map[string]any
	if err := json.Unmarshal(data, &source); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(confinedAstraCatalog, &embedded); err != nil {
		t.Fatal(err)
	}
	model := source["models"].([]any)[0].(map[string]any)
	if model["slug"] != "gpt-6-astra" || model["tool_mode"] != "code_mode_only" {
		t.Fatal("wrong source capture")
	}
	model["tool_mode"] = "direct"
	model["apply_patch_tool_type"] = nil
	want, _ := json.Marshal(source)
	got, _ := json.Marshal(embedded)
	if !bytes.Equal(got, want) {
		t.Fatal("catalog changed beyond verified tool-mode/native-patch restrictions")
	}
}

func TestConfinedLegacyResumeEffortAndUnexpectedSelection(t *testing.T) {
	var captured map[string]any
	for _, line := range replay(t, "supervisor_gate") {
		var response map[string]any
		if json.Unmarshal(line.Msg, &response) != nil {
			continue
		}
		result, ok := response["result"].(map[string]any)
		if !ok {
			continue
		}
		if result["thread"] != nil && result["model"] == confinedModel && result["reasoningEffort"] == nil {
			captured = response
			break
		}
	}
	if captured == nil {
		t.Fatal("missing real pre-change null-effort resume")
	}
	captured["id"] = 2
	result := captured["result"].(map[string]any)
	state := t.TempDir()
	os.Mkdir(filepath.Join(state, confinedHome), 0700)
	os.WriteFile(filepath.Join(state, confinedInstructions), []byte(confinedInstructionsHeader+"trusted current instructions"), 0600)
	a, _ := New(nil)
	spec := agent.Spec{Model: confinedModel, Effort: "low", StateDir: state, ResumeID: result["thread"].(map[string]any)["id"].(string), Confine: &agent.Confinement{}}
	for _, mutation := range []struct {
		name, model string
		effort      any
		refused     bool
	}{
		{"legacy-null-effort", confinedModel, nil, false},
		{"unknown-model", "unknown", nil, true},
		{"different-verified-model", "gpt-6-astra", nil, true},
		{"unsupported-effort", confinedModel, "none", true},
		{"wrong-effort", confinedModel, "high", true},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			result["model"], result["reasoningEffort"] = mutation.model, mutation.effort
			response, _ := json.Marshal(captured)
			codec := a.NewCodec(spec)
			codec.Input(agent.Input{ID: "next-turn", Text: "fixture"})
			actions := codec.Decode(agent.Output, response)
			if mutation.refused {
				if len(actions.Write) != 0 || len(actions.Events) != 1 || actions.Events[0].Reason != agent.BlockedAtStart {
					t.Fatal("unexpected actual selection accepted", actions)
				}
				return
			}
			if len(actions.Write) != 1 || parse(t, actions.Write[0]).Method != "thread/inject_items" {
				t.Fatal("legacy resume lost trusted instruction gate", actions)
			}
			ready := codec.Decode(agent.Output, instructionAck(t, parse(t, actions.Write[0]).ID))
			if len(ready.Write) != 1 || parse(t, ready.Write[0]).Params["effort"] != "low" {
				t.Fatal("legacy resume did not enforce configured effort on next turn", ready)
			}
		})
	}
	result["model"], result["reasoningEffort"] = confinedModel, nil
	response, _ := json.Marshal(captured)
	for _, freshResume := range []bool{false, true} {
		fresh := spec
		if !freshResume {
			fresh.ResumeID = ""
		}
		codec := a.NewCodec(fresh)
		if freshResume {
			codec.Open()
		}
		actions := codec.Decode(agent.Output, response)
		if len(actions.Write) != 0 || len(actions.Events) != 1 || actions.Events[0].Reason != agent.BlockedAtStart {
			t.Fatal("null-effort compatibility escaped retained resume recovery", freshResume, actions)
		}
	}
}

func TestConfinedModelChoosesAnAcceptedSelection(t *testing.T) {
	a, _ := New(nil)
	chooser, ok := a.(agent.ConfinedModelChooser)
	if !ok {
		t.Fatal("adapter does not choose a confined model")
	}
	for _, c := range []struct{ model, effort, wantModel, wantEffort string }{
		{confinedModel, "high", confinedModel, "high"},
		{"gpt-6-astra", "ultra", "gpt-6-astra", "ultra"},
		{"gpt-6-astra", "none", "gpt-6-astra", ""},
		{"gpt-6.1-sol", "high", confinedModel, "high"},
		{"gpt-6.1-sol", "ultra", confinedModel, ""},
		{"", "", confinedModel, ""},
	} {
		model, effort := chooser.ConfinedModel(c.model, c.effort)
		if model != c.wantModel || effort != c.wantEffort {
			t.Errorf("%s/%s: got %s/%s, want %s/%s", c.model, c.effort, model, effort, c.wantModel, c.wantEffort)
		}
		if _, err := confinedModelCatalog(model, effort); err != nil {
			t.Errorf("%s/%s: chosen %s/%s is refused: %v", c.model, c.effort, model, effort, err)
		}
	}
}
