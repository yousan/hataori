package slack

import "github.com/yousan/hataori/internal/surface"

// uploadProgressIdentity contains caller-supplied opaque, nonsecret identities,
// never a path, source bytes, upload URL or provider error. The integration must
// authenticate and normalize each observation before supplying it here.
type uploadProgressIdentity struct {
	Workspace string
	Target    surface.Conversation
	Attempt   string
	File      string
}

type uploadProgressStep uint8

const (
	uploadProgressAllocate uploadProgressStep = iota + 1
	uploadProgressTransfer
	uploadProgressComplete
)

type uploadProgressOutcome uint8

const (
	uploadProgressSucceeded uploadProgressOutcome = iota + 1
	uploadProgressFailed
	uploadProgressUnknown
	uploadProgressCancelled
)

// Bytes is the confirmed transferred length, and is zero for other steps.
// Succeeded at the transfer step requires exactly the preflight length.
type uploadProgressFact struct {
	Identity uploadProgressIdentity
	Step     uploadProgressStep
	Outcome  uploadProgressOutcome
	Bytes    int64
}

type uploadProgressReason string

const (
	uploadProgressPendingReason    uploadProgressReason = "pending"
	uploadProgressInvalidReason    uploadProgressReason = "invalid_facts"
	uploadProgressFailedReason     uploadProgressReason = "step_failed"
	uploadProgressUnknownReason    uploadProgressReason = "step_unconfirmed"
	uploadProgressCancelledReason  uploadProgressReason = "cancelled"
	uploadProgressIncompleteReason uploadProgressReason = "incomplete_transfer"
)

// Uncertain means completion may have occurred and needs reconciliation. A
// refused history containing a matching confirmed completion is also uncertain:
// contradictions prevent a delivery claim, but cannot establish non-delivery.
// Unknown allocation/transfer alone does not imply delivery uncertainty.
//
// Invalid_facts with Uncertain=false means no well-formed possible completion
// was recognized for this identity in the supplied history. It permits diagnosis
// only, never a blind retry. Neither false flag proves non-delivery or complete
// evidence; integration must independently reconcile prior attempts and own any
// retry decision. No advice from this reducer grants retry permission.
type uploadProgressAdvice struct {
	Delivered      bool
	Uncertain      bool
	PreserveSource bool
	Reason         uploadProgressReason
}

// reduceUploadProgress evaluates an ordered history for one file/attempt/target.
// Exact repeats are idempotent. Conflicts, missing steps and foreign identities
// refuse the entire history. Failure/unknown/cancellation terminates an attempt;
// later success cannot erase it. In particular an unknown completion must be
// reconciled outside this reducer, never turned into a blind retry instruction.
//
// This offline helper issues no operations, retains no inputs and touches no
// local source. Even delivery advice grants no permission to remove the source.
// Integration owns serialization, evidence capture, recovery and persistence;
// this is neither a wire decoder nor an upload driver.
func reduceUploadProgress(id uploadProgressIdentity, expected int64, facts []uploadProgressFact) uploadProgressAdvice {
	advice := uploadProgressAdvice{PreserveSource: true, Reason: uploadProgressPendingReason}
	possibleCompletion := false
	refuse := func() uploadProgressAdvice {
		advice.Delivered = false
		advice.Uncertain = advice.Uncertain || possibleCompletion
		advice.Reason = uploadProgressInvalidReason
		return advice
	}
	if id.Workspace == "" || id.Target.Channel == "" || id.Attempt == "" || id.File == "" {
		return refuse()
	}
	// A refusal anywhere in the history must preserve possible completion,
	// including confirmed completion before/after a conflict or out of order.
	// A valid successful history still reports Delivered=true, Uncertain=false.
	for _, fact := range facts {
		if fact.Identity == id && fact.Step == uploadProgressComplete && fact.Bytes == 0 &&
			(fact.Outcome == uploadProgressSucceeded || fact.Outcome == uploadProgressUnknown || fact.Outcome == uploadProgressCancelled) {
			possibleCompletion = true
		}
	}
	if expected < 0 {
		return refuse()
	}
	var seen [3]uploadProgressFact
	next := uploadProgressAllocate
	terminal := false
	for _, fact := range facts {
		if fact.Identity != id || fact.Step < uploadProgressAllocate || fact.Step > uploadProgressComplete ||
			fact.Outcome < uploadProgressSucceeded || fact.Outcome > uploadProgressCancelled ||
			fact.Bytes < 0 || fact.Bytes > expected || (fact.Step != uploadProgressTransfer && fact.Bytes != 0) {
			return refuse()
		}
		prior := seen[fact.Step-1]
		if prior.Step != 0 {
			if prior != fact {
				return refuse()
			}
			continue
		}
		if terminal || fact.Step != next {
			return refuse()
		}
		seen[fact.Step-1] = fact
		next++
		if fact.Outcome != uploadProgressSucceeded {
			terminal = true
			switch fact.Outcome {
			case uploadProgressFailed:
				advice.Reason = uploadProgressFailedReason
			case uploadProgressUnknown:
				advice.Reason = uploadProgressUnknownReason
				advice.Uncertain = fact.Step == uploadProgressComplete
			case uploadProgressCancelled:
				advice.Reason = uploadProgressCancelledReason
				// Cancellation while completing cannot prove non-delivery.
				advice.Uncertain = advice.Uncertain || fact.Step == uploadProgressComplete
			}
			continue
		}
		if fact.Step == uploadProgressTransfer && fact.Bytes != expected {
			terminal = true
			advice.Reason = uploadProgressIncompleteReason
		}
		if fact.Step == uploadProgressComplete {
			advice.Delivered = true
			advice.Reason = ""
		}
	}
	return advice
}
