package supervisor

import "errors"

// reminderQuotaOwnThread is an explicit scope fact. Unknown is not absence.
type reminderQuotaOwnThread uint8

const (
	reminderQuotaOwnThreadUnknown reminderQuotaOwnThread = iota
	reminderQuotaOwnThreadAbsent
	reminderQuotaOwnThreadPresent
)

// reminderQuotaOwner is the caller's established ownership class in the scope,
// not the destination to which a due wake might eventually fall back.
type reminderQuotaOwner uint8

const (
	reminderQuotaOwnerUnknown reminderQuotaOwner = iota
	reminderQuotaOwn
	reminderQuotaConversation
)

// reminderQuotaOccupancy contains authoritative, normalized facts for one
// scope. CountsKnown asserts that BOTH counts are complete for that scope.
// Open includes every open reminder, including those carried by an unaccepted
// due wake; given and cancelled reminders are excluded. Conversations counts
// the subset owned by ALL conversations together, including closed/replaced
// conversations whose reminders remain open, not just the requesting one.
// OwnThread describes current presence; an absent own thread may still have
// reminders in Open from before it disappeared.
// The caller must establish scope membership and ownership before counting.
type reminderQuotaOccupancy struct {
	OwnThread     reminderQuotaOwnThread
	CountsKnown   bool
	Open          int
	Conversations int
}

// checkReminderQuota decides whether one new reminder fits the supplied facts.
// It is an unwired, pure policy check: success neither reserves capacity nor
// authorizes a reminder or proves concurrent runtime safety. Integration must
// serialize the entire authoritative count/check/insert operation across all
// callers of the scope, and recount after any competing insert. No persistence,
// wake routing, ownership inference or state transition happens here.
func checkReminderQuota(max int, owner reminderQuotaOwner, occupancy reminderQuotaOccupancy) error {
	if max < 0 || !occupancy.CountsKnown || occupancy.Open < 0 || occupancy.Conversations < 0 || occupancy.Conversations > occupancy.Open {
		return errors.New("reminder quota: missing or inconsistent counts")
	}
	if occupancy.OwnThread != reminderQuotaOwnThreadAbsent && occupancy.OwnThread != reminderQuotaOwnThreadPresent {
		return errors.New("reminder quota: unknown own-thread presence")
	}
	if owner != reminderQuotaOwn && owner != reminderQuotaConversation {
		return errors.New("reminder quota: unknown caller ownership")
	}
	if occupancy.OwnThread == reminderQuotaOwnThreadAbsent && owner == reminderQuotaOwn {
		return errors.New("reminder quota: ownership contradicts absent own thread")
	}
	if occupancy.Open >= max {
		return errors.New("reminder quota: reminders_max reached")
	}
	if occupancy.OwnThread == reminderQuotaOwnThreadPresent && owner == reminderQuotaConversation && occupancy.Conversations >= max/2 {
		return errors.New("reminder quota: conversation share reached")
	}
	return nil
}
