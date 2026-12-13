package core

import (
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// TestDecideWorkerFallback starts every case from one turn that moves and
// changes one value, so that dropping any one condition from the decision
// turns a hold case into a move and fails.
func TestDecideWorkerFallback(t *testing.T) {
	base := workerFallbackInput{
		Outcome:       "failure",
		Reason:        "limit",
		Kind:          control.KindOrdinary,
		Agent:         "codex",
		FallbackAgent: "claude",
	}
	tests := []struct {
		name string
		edit func(*workerFallbackInput)
		move bool
		hold workerFallbackHold
	}{
		{"worker limit failure with a different fallback moves", func(*workerFallbackInput) {}, true, workerFallbackMove},
		{"no fallback", func(in *workerFallbackInput) { in.FallbackAgent = "" }, false, workerFallbackNoFallback},
		{"fallback agent is the current agent", func(in *workerFallbackInput) { in.FallbackAgent = "codex" }, false, workerFallbackSameAgent},
		{"already moved once", func(in *workerFallbackInput) { in.Moved = true }, false, workerFallbackAlreadyMoved},
		{"outcome completion", func(in *workerFallbackInput) { in.Outcome = "completion" }, false, workerFallbackNotFailure},
		{"outcome blocked", func(in *workerFallbackInput) { in.Outcome = "blocked" }, false, workerFallbackNotFailure},
		{"outcome empty", func(in *workerFallbackInput) { in.Outcome = "" }, false, workerFallbackNotFailure},
		{"reason crashed", func(in *workerFallbackInput) { in.Reason = "crashed" }, false, workerFallbackNotLimit},
		{"reason login", func(in *workerFallbackInput) { in.Reason = "login" }, false, workerFallbackNotLimit},
		{"reason empty", func(in *workerFallbackInput) { in.Reason = "" }, false, workerFallbackNotLimit},
		{"supervisor thread", func(in *workerFallbackInput) { in.Kind = control.KindSupervisor }, false, workerFallbackNotWorker},
		{"conversation thread", func(in *workerFallbackInput) { in.Kind = control.KindConversation }, false, workerFallbackNotWorker},
		{"lookup thread", func(in *workerFallbackInput) { in.Kind = control.KindLookup }, false, workerFallbackNotWorker},
		{"confined thread", func(in *workerFallbackInput) { in.Confined = true }, false, workerFallbackNotWorker},
		{"unknown kind", func(in *workerFallbackInput) { in.Kind = "" }, false, workerFallbackNotWorker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := base
			tt.edit(&in)
			move, hold := decideWorkerFallback(in)
			if move != tt.move || hold != tt.hold {
				t.Fatalf("decideWorkerFallback(%+v) = %v, %q; want %v, %q", in, move, hold, tt.move, tt.hold)
			}
		})
	}
}
