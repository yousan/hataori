package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The real candidate exposed apply_patch despite empty environments. Execution
// refusal is not sufficient evidence for the NoWriteTools launch attestation.
func TestConfinedCatalogRejectsCapturedNativePatch(t *testing.T) {
	data, err := os.ReadFile("testdata/0.173.0/supervisor_luna_rejected_patch/response-items.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range bytes.Split(data, []byte("\n")) {
		var row struct {
			Payload struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &row) == nil && row.Payload.Type == "custom_tool_call" && row.Payload.Name == "apply_patch" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing real native-patch counterexample")
	}
	// Pin the actual previous main-branch bytes, not only our reconstruction.
	previousSHA256 := map[string]string{
		"gpt-6-luna":  "cc669bc165f6f6611d5954b771dcc0e9855846529962f36f37e1aa543134d4d7",
		"gpt-6-astra": "0ffd7058ac135c171ea288e1f31ae0921f722b3422c0d5d5722cb6c1ca81a8a8",
	}
	for _, model := range []string{confinedModel, "gpt-6-astra"} {
		t.Run(model, func(t *testing.T) {
			catalog, err := confinedModelCatalog(model, "low")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(catalog, []byte(`"apply_patch_tool_type": null`)) {
				t.Fatal("verified catalog still exposes the captured native write tool")
			}
			previous := bytes.Replace(catalog, []byte(`"apply_patch_tool_type": null`), []byte(`"apply_patch_tool_type": "freeform"`), 1)
			if got := fmt.Sprintf("%x", sha256.Sum256(previous)); got != previousSHA256[model] {
				t.Fatal("migration no longer recognizes the actual previously generated catalog", got)
			}
			if !recognizedConfinedCatalog(previous) {
				t.Fatal("exact previous generated state cannot be upgraded")
			}
			if recognizedConfinedCatalog(append(previous, '\n')) {
				t.Fatal("unrecognized state would be overwritten")
			}
			savedLuna, savedAstra := confinedCatalog, confinedAstraCatalog
			t.Cleanup(func() { confinedCatalog, confinedAstraCatalog = savedLuna, savedAstra })
			if model == confinedModel {
				confinedCatalog = previous
			} else {
				confinedAstraCatalog = previous
			}
			if _, err := confinedModelCatalog(model, "low"); err == nil {
				t.Fatal("catalog admission accepted the rejected native patch configuration")
			}
		})
	}
}

func TestConfinedCurrentCatalogsMatchCandidateCaptures(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		catalog []byte
	}{{"supervisor_luna_verified", confinedCatalog}, {"supervisor_astra_verified", confinedAstraCatalog}} {
		data, err := os.ReadFile("testdata/0.173.0/" + fixture.name + "/catalog.json")
		if err != nil {
			t.Fatal(err)
		}
		var captured, embedded any
		if err := json.Unmarshal(data, &captured); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(fixture.catalog, &embedded); err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(captured)
		got, _ := json.Marshal(embedded)
		if !bytes.Equal(want, got) {
			t.Fatal("runtime catalog differs from the actual candidate fixture", fixture.name)
		}
	}
	version, err := os.ReadFile("testdata/0.173.0/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(version)) != confinedVersion {
		t.Fatal("verified version differs from the captured candidate")
	}
}
