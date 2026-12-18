package supervisor

import (
	"errors"

	"github.com/yousan/hataori/internal/control"
)

// reminderCancelCaller contains normalized, already authenticated caller facts.
// CurrentOwnThread must be resolved independently within Scope; it is never
// inferred from the caller's claim or from a reminder with no recorded owner.
type reminderCancelCaller struct {
	Scope            string
	Thread           control.ThreadID
	Kind             control.ThreadKind
	CurrentOwnThread control.ThreadID
}

// reminderCancelSnapshot is an explicit current snapshot, not a store lookup.
// LegacyScopeOwned must identify a known legacy scope-owned record; a missing
// owner alone does not establish that fact. OwnerHandedOver must identify that
// the owning conversation is closed, failed or gone, so that the own thread's
// reader gives the reminder (ownsReminder); it is never inferred from a caller's
// claim. PendingWake is true for any assigned
// wake, including a held or not-yet-delivered wake. Unknown state stays ineligible.
type reminderCancelSnapshot struct {
	Reminder         Reminder
	Scope            string
	OwnerThread      control.ThreadID
	LegacyScopeOwned bool
	OwnerHandedOver  bool
	State            string
	PendingWake      bool
}

// reminderCancelEligibility retains only the requested number, never the
// source reminder, note, due time or ownership metadata. It is advisory only:
// it is neither authentication, durable authorization nor a cancellation receipt.
type reminderCancelEligibility struct {
	Number int64 `json:"number"`
}

// All refusals are indistinguishable, including missing and foreign reminders.
var errReminderCancelIneligible = errors.New("remind: reminder is not eligible for cancellation")

// assessReminderCancellation is intentionally unwired and performs no reads or
// writes. Its caller must authenticate and resolve facts before calling it.
// An eventual cancellation must atomically recheck scope, ownership, state and
// wake assignment with the update; this result cannot authorize a later write.
func assessReminderCancellation(caller reminderCancelCaller, number int64, current *reminderCancelSnapshot) (reminderCancelEligibility, error) {
	refused := func() (reminderCancelEligibility, error) {
		return reminderCancelEligibility{}, errReminderCancelIneligible
	}
	if caller.Scope == "" || caller.Thread <= 0 ||
		(caller.Kind != control.KindSupervisor && caller.Kind != control.KindConversation) {
		return refused()
	}
	if current == nil || number <= 0 || current.Reminder.Number != number || current.Scope != caller.Scope {
		return refused()
	}
	if current.State != reminderOpen || current.PendingWake {
		return refused()
	}
	if current.LegacyScopeOwned {
		// A legacy record has no thread owner. Contradictory or unknown facts
		// cannot use this compatibility rule, and conversations never use it.
		if current.OwnerThread != 0 || caller.Kind != control.KindSupervisor || caller.CurrentOwnThread != caller.Thread {
			return refused()
		}
	} else if current.OwnerThread <= 0 {
		return refused()
	} else if current.OwnerThread != caller.Thread {
		// A closed, failed or gone conversation's reminder wakes the own
		// thread, which lists it with its note: the current own thread may
		// cancel it, and nobody else.
		if !current.OwnerHandedOver || caller.Kind != control.KindSupervisor || caller.CurrentOwnThread != caller.Thread {
			return refused()
		}
	}
	return reminderCancelEligibility{Number: number}, nil
}
