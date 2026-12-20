package supervisor

import (
	"strings"
	"testing"
)

// Hataori's layer says what an outside-text mark does, for the rules whose
// runtime is merged (row O2 of docs/testing/outside-text-layer-acceptance.md,
// #2922). Each sentence is asserted on its own, so removing one fails the
// test. The comment of each row names the runtime test that proves it.
func TestLayerSaysWhatAnOutsideMarkDoes(t *testing.T) {
	for _, c := range []struct{ point, want string }{
		// TestOutsideInputAndMarkCommitTogether
		{"outside text marks the conversation",
			"after hataori gives a conversation outside text, that conversation is marked."},
		// TestOutsideMarkAtSendAcceptanceMakesAProposal (sends),
		// TestOutsideMarkSurvivesSleepReopenRestartAndReplacement (starts)
		{"starts and sends become proposals under act",
			"Under `act`, a marked conversation's starts and sends become proposals."},
		// TestOutsideFilesRefuseUserFilesAndEveryWriteUnderAct
		{"no user's file, and no file under act",
			"A marked conversation changes none of the user's files, and under `act` it writes no file."},
		// TestOutsideMarkSurvivesSleepReopenRestartAndReplacement
		{"nothing removes the mark",
			"No resume, restart, sleep, close, reopen or replacement removes a conversation's mark."},
	} {
		if !strings.Contains(Layer, c.want) {
			t.Errorf("hataori's layer does not say %s: %s", c.point, c.want)
		}
	}
}

// The outside-text mark is kept apart from the mark on the supervisor's
// messages to a thread, and the layer says nothing yet of the rules whose
// runtime is not merged: marked leaves (#882) and recorded files (#883).
func TestLayerKeepsTheOutsideMarkApart(t *testing.T) {
	if !strings.Contains(Layer, "hataori marks your messages to a thread as the supervisor's; an answer to a thread's question is not marked.") {
		t.Error("hataori's layer lost the supervisor's message mark")
	}
	start := strings.Index(Layer, "- Outside text:")
	if start < 0 {
		t.Fatal("hataori's layer has no point on outside text")
	}
	point, _, _ := strings.Cut(Layer[start:], "\n")
	if strings.Contains(point, "supervisor's") {
		t.Errorf("the outside-text point mixes in the supervisor's message mark: %s", point)
	}
	for _, pending := range []string{"leave", "left", "record"} {
		if strings.Contains(strings.ToLower(point), pending) {
			t.Errorf("the outside-text point says %q, of a rule whose runtime is not merged: %s", pending, point)
		}
	}
}
