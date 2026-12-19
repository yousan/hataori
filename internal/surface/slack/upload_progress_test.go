package slack

import (
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized domain observations, not invented service payloads.
func uploadProgressFixture() (uploadProgressIdentity, []uploadProgressFact) {
	id := uploadProgressIdentity{"workspace", surface.Conversation{Channel: "channel", Thread: "root"}, "attempt", "file"}
	return id, []uploadProgressFact{
		{id, uploadProgressAllocate, uploadProgressSucceeded, 0},
		{id, uploadProgressTransfer, uploadProgressSucceeded, 12},
		{id, uploadProgressComplete, uploadProgressSucceeded, 0},
	}
}

func TestUploadProgressPartialBoundaries(t *testing.T) {
	id, facts := uploadProgressFixture()
	for n := 0; n <= len(facts); n++ {
		got := reduceUploadProgress(id, 12, facts[:n])
		if got.Delivered != (n == 3) || got.Uncertain || !got.PreserveSource {
			t.Fatalf("boundary %d: %+v", n, got)
		}
		if n < 3 && got.Reason != uploadProgressPendingReason {
			t.Fatalf("boundary %d reason: %q", n, got.Reason)
		}
	}
	// Every step can be observed again, including after later steps.
	repeated := []uploadProgressFact{facts[0], facts[0], facts[1], facts[0], facts[1], facts[2], facts[2], facts[0]}
	if got := reduceUploadProgress(id, 12, repeated); !got.Delivered || got.Reason != "" {
		t.Fatalf("exact repeats: %+v", got)
	}
	facts[1].Bytes = 0
	if got := reduceUploadProgress(id, 0, facts); !got.Delivered {
		t.Fatalf("confirmed empty file: %+v", got)
	}
}

func TestUploadProgressRefusesForeignAndOutOfOrderFacts(t *testing.T) {
	changes := map[string]func(*uploadProgressFact){
		"workspace": func(f *uploadProgressFact) { f.Identity.Workspace = "other" },
		"channel":   func(f *uploadProgressFact) { f.Identity.Target.Channel = "other" },
		"thread":    func(f *uploadProgressFact) { f.Identity.Target.Thread = "other" },
		"attempt":   func(f *uploadProgressFact) { f.Identity.Attempt = "other" },
		"file":      func(f *uploadProgressFact) { f.Identity.File = "other" },
		"step":      func(f *uploadProgressFact) { f.Step = 99 },
		"outcome":   func(f *uploadProgressFact) { f.Outcome = 0 },
		"bytes":     func(f *uploadProgressFact) { f.Bytes = -1 },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			for index := range 3 {
				id, facts := uploadProgressFixture()
				change(&facts[index])
				assertUploadProgressRefused(t, reduceUploadProgress(id, 12, facts))
			}
		})
	}
	for _, order := range [][]int{{1}, {2}, {0, 2}, {1, 0, 2}, {2, 1, 0}} {
		id, facts := uploadProgressFixture()
		var reordered []uploadProgressFact
		for _, index := range order {
			reordered = append(reordered, facts[index])
		}
		assertUploadProgressRefused(t, reduceUploadProgress(id, 12, reordered))
	}
	for _, bytes := range []int64{1, 13} {
		id, facts := uploadProgressFixture()
		facts[0].Bytes = bytes
		assertUploadProgressRefused(t, reduceUploadProgress(id, 12, facts))
	}
}

func TestUploadProgressFailureAndUncertaintyCannotBecomeDelivery(t *testing.T) {
	for index := range 3 {
		for _, outcome := range []uploadProgressOutcome{uploadProgressFailed, uploadProgressUnknown, uploadProgressCancelled} {
			id, facts := uploadProgressFixture()
			facts[index].Outcome = outcome
			got := reduceUploadProgress(id, 12, facts[:index+1])
			uncertain := index == 2 && (outcome == uploadProgressUnknown || outcome == uploadProgressCancelled)
			want := map[uploadProgressOutcome]uploadProgressReason{
				uploadProgressFailed: uploadProgressFailedReason, uploadProgressUnknown: uploadProgressUnknownReason,
				uploadProgressCancelled: uploadProgressCancelledReason,
			}[outcome]
			if got.Delivered || !got.PreserveSource || got.Uncertain != uncertain || got.Reason != want {
				t.Fatalf("step %d outcome %d: %+v", index, outcome, got)
			}
			duplicate := append(append([]uploadProgressFact{}, facts[:index+1]...), facts[index])
			if repeated := reduceUploadProgress(id, 12, duplicate); repeated != got {
				t.Fatalf("terminal repeat changed advice: %+v != %+v", repeated, got)
			}
			// A later conflicting success must never erase a lost completion.
			success := facts[index]
			success.Outcome = uploadProgressSucceeded
			conflict := append(duplicate, success)
			refused := reduceUploadProgress(id, 12, conflict)
			assertUploadProgressRefused(t, refused)
			if refused.Uncertain != (uncertain || index == 2) {
				t.Fatalf("conflict erased uncertainty: %+v", refused)
			}
			if index < 2 {
				refused := reduceUploadProgress(id, 12, facts)
				assertUploadProgressRefused(t, refused)
				if !refused.Uncertain {
					t.Fatalf("later confirmed completion lost after terminal step: %+v", refused)
				}
			}
		}
	}
	id, facts := uploadProgressFixture()
	facts[1].Bytes = 4
	got := reduceUploadProgress(id, 12, facts[:2])
	if got.Delivered || !got.PreserveSource || got.Reason != uploadProgressIncompleteReason {
		t.Fatalf("partial copy: %+v", got)
	}
	assertUploadProgressRefused(t, reduceUploadProgress(id, 12, facts))
	facts[1].Bytes = 13
	assertUploadProgressRefused(t, reduceUploadProgress(id, 12, facts))
}

func TestUploadProgressInvalidIdentity(t *testing.T) {
	id, _ := uploadProgressFixture()
	for _, invalid := range []uploadProgressIdentity{
		{}, {Target: id.Target, Attempt: id.Attempt, File: id.File},
		{Workspace: id.Workspace, Attempt: id.Attempt, File: id.File},
		{Workspace: id.Workspace, Target: id.Target, File: id.File},
		{Workspace: id.Workspace, Target: id.Target, Attempt: id.Attempt},
	} {
		assertUploadProgressRefused(t, reduceUploadProgress(invalid, 12, nil))
	}
	assertUploadProgressRefused(t, reduceUploadProgress(id, -1, nil))
}

func TestUploadProgressRefusalPreservesLaterCompletionUncertainty(t *testing.T) {
	for _, outcome := range []uploadProgressOutcome{uploadProgressUnknown, uploadProgressCancelled} {
		id, facts := uploadProgressFixture()
		lost := facts[2]
		lost.Outcome = outcome
		foreign := facts[0]
		foreign.Identity.Attempt = "other"
		conflict := facts[1]
		conflict.Bytes = 4
		for _, history := range [][]uploadProgressFact{
			{facts[0], facts[1], foreign, lost},
			{facts[0], facts[1], conflict, lost},
			{facts[0], facts[1], facts[2], lost},
			{lost, facts[0], facts[1]},
		} {
			got := reduceUploadProgress(id, 12, history)
			assertUploadProgressRefused(t, got)
			if !got.Uncertain {
				t.Fatalf("refusal hid completion uncertainty: %+v", got)
			}
		}
		lost.Identity.Attempt = "other"
		got := reduceUploadProgress(id, 12, append(facts[:2], lost))
		assertUploadProgressRefused(t, got)
		if got.Uncertain {
			t.Fatalf("foreign completion attached uncertainty: %+v", got)
		}
	}
}

func TestUploadProgressRefusalPreservesConfirmedCompletion(t *testing.T) {
	id, facts := uploadProgressFixture()
	foreign := facts[0]
	foreign.Identity.File = "other-file"
	conflict := facts[1]
	conflict.Bytes = 4
	failed := facts[2]
	failed.Outcome = uploadProgressFailed
	for name, history := range map[string][]uploadProgressFact{
		"later transfer conflict": {facts[0], facts[1], facts[2], conflict},
		"later foreign fact":      {facts[0], facts[1], facts[2], foreign},
		"out of order completion": {facts[2], facts[0], facts[1]},
		"earlier foreign fact":    {foreign, facts[0], facts[1], facts[2]},
		"earlier partial copy":    {facts[0], conflict, facts[2]},
		"conflicting completion":  {facts[0], facts[1], facts[2], failed},
		"failed then confirmed":   {facts[0], facts[1], failed, facts[2]},
	} {
		t.Run(name, func(t *testing.T) {
			got := reduceUploadProgress(id, 12, history)
			assertUploadProgressRefused(t, got)
			if !got.Uncertain {
				t.Fatalf("refusal hid confirmed completion: %+v", got)
			}
		})
	}
	got := reduceUploadProgress(id, -1, facts)
	assertUploadProgressRefused(t, got)
	if !got.Uncertain {
		t.Fatalf("invalid length hid confirmed completion: %+v", got)
	}
	// A foreign or malformed completion cannot supply evidence for this file.
	for _, completion := range []uploadProgressFact{
		{foreign.Identity, uploadProgressComplete, uploadProgressSucceeded, 0},
		{id, uploadProgressComplete, uploadProgressSucceeded, 1},
		{id, uploadProgressComplete, 99, 0},
	} {
		got := reduceUploadProgress(id, 12, append(facts[:2:2], completion))
		assertUploadProgressRefused(t, got)
		if got.Uncertain {
			t.Fatalf("unrecognized completion supplied uncertainty: %+v", got)
		}
	}
}

func assertUploadProgressRefused(t *testing.T, got uploadProgressAdvice) {
	t.Helper()
	if got.Delivered || !got.PreserveSource || got.Reason != uploadProgressInvalidReason {
		t.Fatalf("expected fixed refusal: %+v", got)
	}
}
