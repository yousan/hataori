package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/yousan/hataori/internal/agent"
)

// ordinaryCaptureVersion is the CLI version of the retained ordinary launch
// capture; it moves only with a new capture, not with the confined version.
const ordinaryCaptureVersion = "0.163.0"

// ValidateSelection reports only captured compatibility. It does not probe,
// launch, read native configuration, or establish account/model availability.
// Confined support is exactly the existing admission check; ordinary support
// is independently bounded by the retained ordinary launch capture.
func (a *Adapter) ValidateSelection(r agent.SelectionRequest) agent.SelectionResult {
	unknown := func(reason string) agent.SelectionResult {
		return agent.SelectionResult{State: agent.SelectionUnknown, Reason: reason}
	}
	if r.Platform != "linux" {
		return unknown("model selection is not verified for this CLI version and platform")
	}
	confined := strings.TrimPrefix(confinedVersion, "codex-cli ")
	switch r.Mode {
	case agent.SelectionOrdinary:
		if r.Version != ordinaryCaptureVersion {
			return unknown("model selection is not verified for this CLI version and platform")
		}
		// testdata/0.163.0/start records this exact ordinary launch and
		// matching model/effort response. Confined catalogs do not prove
		// other ordinary combinations, aliases or native defaults.
		if a.sandbox != "workspace-write" || a.approvalPolicy != "never" || r.Selection != (agent.Selection{Model: "gpt-6-luna", Effort: "low"}) {
			return unknown("ordinary model selection is not verified for this launch configuration and pair")
		}
		return agent.SelectionResult{State: agent.SelectionSupported, Selection: r.Selection,
			Revision: "codex-0.163.0-linux-ordinary-start-luna-low-v1"}
	case agent.SelectionConfined:
		if r.Version != confined {
			return unknown("model selection is not verified for this CLI version and platform")
		}
		data, err := confinedModelCatalog(r.Selection.Model, r.Selection.Effort)
		if err != nil {
			return agent.SelectionResult{State: agent.SelectionUnsupported, Reason: err.Error()}
		}
		selection := r.Selection
		if selection.Effort == "" {
			var catalog struct {
				Models []struct {
					Default string `json:"default_reasoning_level"`
				} `json:"models"`
			}
			if err := json.Unmarshal(data, &catalog); err != nil || len(catalog.Models) != 1 {
				return unknown("verified confined catalog is unreadable")
			}
			selection.Effort = catalog.Models[0].Default
		}
		sum := sha256.Sum256(data)
		return agent.SelectionResult{State: agent.SelectionSupported, Selection: selection,
			Revision: "codex-" + confined + "-linux-confined-" + hex.EncodeToString(sum[:])}
	case agent.SelectionExisting:
		return unknown("changing a running or existing session is not a verified adapter capability")
	default:
		return agent.SelectionResult{State: agent.SelectionUnsupported, Reason: "unsupported selection mode"}
	}
}

var _ agent.SelectionValidator = (*Adapter)(nil)
