package slack

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are explicit normalized planner inputs, not captured Slack responses.
var lampTestMessage = surface.MessageRef{Conv: surface.Conversation{Channel: "channel", Thread: "thread"}, ID: "message"}

func TestLampPlanEveryTransition(t *testing.T) {
	statuses := []surface.Status{surface.NoStatus, surface.Working, surface.Waiting, surface.Done, surface.Failed}
	for _, from := range statuses {
		for _, to := range statuses {
			t.Run(fmt.Sprintf("%d_to_%d", from, to), func(t *testing.T) {
				var observed []lampObservation
				if from != surface.NoStatus {
					observed = []lampObservation{{Message: lampTestMessage, Status: from, Owned: true}}
				}
				var want []lampIntent
				if from != to {
					if to != surface.NoStatus {
						want = append(want, lampIntent{Message: lampTestMessage, Status: to, Add: true})
					}
					if from != surface.NoStatus {
						want = append(want, lampIntent{Message: lampTestMessage, Status: from})
					}
				}
				plan := checkLampPlan(t, lampTestMessage, to, observed, want)
				result := applyLampIntents(observed, plan)
				checkLampPlan(t, lampTestMessage, to, result, nil)
			})
		}
	}
}

func TestLampPlanOwnershipAndMessageIsolation(t *testing.T) {
	otherID := lampTestMessage
	otherID.ID = "other-message"
	otherChannel := lampTestMessage
	otherChannel.Conv.Channel = "other-channel"
	otherThread := lampTestMessage
	otherThread.Conv.Thread = "other-thread"
	for _, foreign := range []lampObservation{
		{Message: lampTestMessage, Status: surface.Working},
		{Message: otherID, Status: surface.Working, Owned: true},
		{Message: otherChannel, Status: surface.Working, Owned: true},
		{Message: otherThread, Status: surface.Working, Owned: true},
		{Message: lampTestMessage, Status: surface.Status(99), Owned: true},
		{Message: lampTestMessage, Status: surface.NoStatus, Owned: true},
	} {
		t.Run(fmt.Sprintf("%+v", foreign), func(t *testing.T) {
			observed := []lampObservation{foreign}
			checkLampPlan(t, lampTestMessage, surface.NoStatus, observed, nil)
			checkLampPlan(t, lampTestMessage, surface.Done, observed, []lampIntent{{Message: lampTestMessage, Status: surface.Done, Add: true}})
			// A foreign desired lamp must not suppress the target's addition.
			if foreign.Status == surface.Working {
				checkLampPlan(t, lampTestMessage, surface.Working, observed, []lampIntent{{Message: lampTestMessage, Status: surface.Working, Add: true}})
			}
		})
	}
	observed := []lampObservation{
		{Message: lampTestMessage, Status: surface.Working, Owned: true},
		{Message: otherID, Status: surface.Waiting, Owned: true},
	}
	plan := checkLampPlan(t, lampTestMessage, surface.Done, observed, []lampIntent{
		{Message: lampTestMessage, Status: surface.Done, Add: true},
		{Message: lampTestMessage, Status: surface.Working},
	})
	result := applyLampIntents(observed, plan)
	checkLampPlan(t, otherID, surface.Waiting, result, nil)
	checkLampPlan(t, otherID, surface.NoStatus, result, []lampIntent{{Message: otherID, Status: surface.Waiting}})
}

func TestLampPlanMultipleStaleAndPartialApplication(t *testing.T) {
	observed := []lampObservation{
		{Message: lampTestMessage, Status: surface.Failed, Owned: true},
		{Message: lampTestMessage, Status: surface.Working, Owned: true},
		{Message: lampTestMessage, Status: surface.Waiting, Owned: true},
		{Message: lampTestMessage, Status: surface.Working, Owned: true}, // duplicate normalized entry
	}
	for _, desired := range []surface.Status{surface.Done, surface.Waiting, surface.NoStatus} {
		t.Run(fmt.Sprint(desired), func(t *testing.T) {
			var want []lampIntent
			if desired == surface.Done {
				want = append(want, lampIntent{Message: lampTestMessage, Status: surface.Done, Add: true})
			}
			want = append(want, lampIntent{Message: lampTestMessage, Status: surface.Working})
			if desired != surface.Waiting {
				want = append(want, lampIntent{Message: lampTestMessage, Status: surface.Waiting})
			}
			want = append(want, lampIntent{Message: lampTestMessage, Status: surface.Failed})
			plan := checkLampPlan(t, lampTestMessage, desired, observed, want)
			// Planning or attempting a write changes no observation. All subsets
			// of accepted intents, including none, must leave the rest pending.
			for accepted := 0; accepted < 1<<len(plan); accepted++ {
				var applied, pending []lampIntent
				for i, intent := range plan {
					if accepted&(1<<i) != 0 {
						applied = append(applied, intent)
					} else {
						pending = append(pending, intent)
					}
				}
				result := applyLampIntents(observed, applied)
				checkLampPlan(t, lampTestMessage, desired, result, pending)
			}
			checkLampPlan(t, lampTestMessage, desired, observed, want)
		})
	}
}

func TestLampPlanInvalidInput(t *testing.T) {
	for _, desired := range []surface.Status{-1, 99} {
		if plan, err := planLamps(lampTestMessage, desired, nil); err == nil || len(plan) != 0 {
			t.Fatalf("invalid status %d: plan=%v err=%v", desired, plan, err)
		}
	}
	for _, message := range []surface.MessageRef{{}, {ID: "message"}, {Conv: lampTestMessage.Conv}} {
		if plan, err := planLamps(message, surface.Done, nil); err == nil || len(plan) != 0 {
			t.Fatalf("invalid message %+v: plan=%v err=%v", message, plan, err)
		}
	}
	channelMessage := lampTestMessage
	channelMessage.Conv.Thread = ""
	checkLampPlan(t, channelMessage, surface.Done, nil, []lampIntent{{Message: channelMessage, Status: surface.Done, Add: true}})
}

func checkLampPlan(t *testing.T, message surface.MessageRef, desired surface.Status, observed []lampObservation, want []lampIntent) []lampIntent {
	t.Helper()
	before := append([]lampObservation(nil), observed...)
	plan, err := planLamps(message, desired, observed)
	if err != nil || !reflect.DeepEqual(plan, want) {
		t.Fatalf("plan=%+v err=%v; want %+v", plan, err, want)
	}
	if !reflect.DeepEqual(observed, before) {
		t.Fatal("planning changed its observation")
	}
	return plan
}

// applyLampIntents models only positively accepted writes, never attempts.
func applyLampIntents(observed []lampObservation, plan []lampIntent) []lampObservation {
	result := append([]lampObservation(nil), observed...)
	for _, intent := range plan {
		if intent.Add {
			result = append(result, lampObservation{Message: intent.Message, Status: intent.Status, Owned: true})
			continue
		}
		var kept []lampObservation
		for _, observation := range result {
			if observation.Message != intent.Message || observation.Status != intent.Status || !observation.Owned {
				kept = append(kept, observation)
			}
		}
		result = kept
	}
	return result
}
