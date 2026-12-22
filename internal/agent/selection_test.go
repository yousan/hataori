package agent

import "testing"

type selectionValidatorFunc func(SelectionRequest) SelectionResult

func (f selectionValidatorFunc) ValidateSelection(r SelectionRequest) SelectionResult { return f(r) }

func TestSelectionValidationFailsClosed(t *testing.T) {
	r := SelectionRequest{Mode: SelectionOrdinary, Selection: Selection{"model-a", "high"}, Version: "captured-v1", Platform: "synthetic"}
	supported := SelectionResult{State: SelectionSupported, Selection: r.Selection, Revision: "catalog-v1"}
	for _, tc := range []struct {
		name string
		edit func(*SelectionRequest, *SelectionResult)
		want SelectionState
	}{
		{"verified pair", func(*SelectionRequest, *SelectionResult) {}, SelectionSupported},
		{"missing version", func(r *SelectionRequest, _ *SelectionResult) { r.Version = "" }, SelectionUnknown},
		{"missing platform", func(r *SelectionRequest, _ *SelectionResult) { r.Platform = "" }, SelectionUnknown},
		{"unknown mode", func(r *SelectionRequest, _ *SelectionResult) { r.Mode = "future-mode" }, SelectionUnsupported},
		{"missing evidence revision", func(_ *SelectionRequest, out *SelectionResult) { out.Revision = "" }, SelectionUnknown},
		{"model substitution", func(_ *SelectionRequest, out *SelectionResult) { out.Selection.Model = "another" }, SelectionUnknown},
		{"effort downgrade", func(_ *SelectionRequest, out *SelectionResult) { out.Selection.Effort = "low" }, SelectionUnknown},
		{"missing effective effort", func(_ *SelectionRequest, out *SelectionResult) { out.Selection.Effort = "" }, SelectionUnknown},
		{"unknown result state", func(_ *SelectionRequest, out *SelectionResult) { out.State = "maybe" }, SelectionUnknown},
		{"explicit unsupported", func(_ *SelectionRequest, out *SelectionResult) {
			out.State, out.Reason = SelectionUnsupported, "unsupported pair"
		}, SelectionUnsupported},
		{"unknown without reason", func(_ *SelectionRequest, out *SelectionResult) { out.State = SelectionUnknown }, SelectionUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, result := r, supported
			tc.edit(&req, &result)
			got := ValidateSelection(selectionValidatorFunc(func(SelectionRequest) SelectionResult { return result }), req)
			if got.State != tc.want {
				t.Fatalf("state = %q, want %q: %+v", got.State, tc.want, got)
			}
			if got.State != SelectionSupported && (got.Selection != (Selection{}) || got.Reason == "") {
				t.Fatalf("refusal advertises an effective pair or omits its reason: %+v", got)
			}
		})
	}
	if got := ValidateSelection(nil, r); got.State != SelectionUnknown {
		t.Fatalf("absent validator = %+v", got)
	}
}

func TestSelectionModeAndDefaultEvidenceAreExplicit(t *testing.T) {
	var seen SelectionRequest
	v := selectionValidatorFunc(func(r SelectionRequest) SelectionResult {
		seen = r
		if r.Mode != SelectionOrdinary {
			return SelectionResult{State: SelectionUnsupported, Reason: "only ordinary launches were captured"}
		}
		return SelectionResult{State: SelectionSupported, Selection: Selection{"native-model", "medium"}, Revision: "fixture-v1"}
	})
	r := SelectionRequest{Mode: SelectionOrdinary, Version: "captured-v1", Platform: "synthetic"}
	got := ValidateSelection(v, r)
	if seen != r || got.State != SelectionSupported || got.Selection != (Selection{"native-model", "medium"}) {
		t.Fatalf("default resolution = %+v, request = %+v", got, seen)
	}
	for _, mode := range []SelectionMode{SelectionConfined, SelectionExisting} {
		r.Mode = mode
		if got := ValidateSelection(v, r); got.State != SelectionUnsupported {
			t.Fatalf("ordinary support authorized %s: %+v", mode, got)
		}
	}
}
