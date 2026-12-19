package supervisor

import "github.com/yousan/hataori/internal/control"

// ReminderDestinationPresence describes explicit caller-normalized facts, not
// the result of this helper looking up a thread. Zero and future values refuse.
type ReminderDestinationPresence uint8

const (
	ReminderDestinationUnknown ReminderDestinationPresence = iota
	ReminderDestinationPresent
	ReminderDestinationGone
	ReminderDestinationLegacy // origin only: predates recorded thread ownership
	ReminderDestinationNoOwn  // own only: scope explicitly has no own thread
)

// ReminderDestinationFact contains identity and lifecycle only. Scope binds even
// a legacy origin or an explicit absence. Gone retains the origin's ID but has
// no remaining kind/state; Legacy and NoOwn have no thread fields at all.
// Present must carry the exact thread's known kind and state. The own fact must
// identify the scope's own thread explicitly, never its newest confined thread.
type ReminderDestinationFact struct {
	Scope    string
	Thread   control.ThreadID
	Kind     control.ThreadKind
	State    control.State
	Presence ReminderDestinationPresence
}

// ReminderDestinationDisposition distinguishes refusal from a known absence.
type ReminderDestinationDisposition uint8

const (
	ReminderDestinationRefused ReminderDestinationDisposition = iota
	ReminderDestinationOrigin
	ReminderDestinationOwn
	ReminderDestinationNone
)

// ReminderDestination returns identity/disposition only. It conveys no text,
// provenance mark or authority to deliver or act on a reminder/decided request.
type ReminderDestination struct {
	Thread      control.ThreadID
	Disposition ReminderDestinationDisposition
}

// SelectReminderDestination is an unwired policy for reminders and decided
// requests. Callers supply trusted, coherent facts for one scope, including an
// explicit own-thread fact. Unknown or contradictory facts refuse; they cannot
// establish legacy ownership or absence. No store, home assignment or dispatch
// happens here. A live thread may be busy: selecting its identity does not
// authorize sending, answering an open question or bypassing wake readiness.
func SelectReminderDestination(scope string, origin, own ReminderDestinationFact) ReminderDestination {
	if scope == "" || origin.Scope != scope || own.Scope != scope ||
		!validReminderDestinationFact(origin, false) || !validReminderDestinationFact(own, true) {
		return ReminderDestination{}
	}
	// One thread cannot simultaneously be gone and live, have two kinds/states,
	// or be both a live origin own thread and an explicit no-own-thread scope.
	if origin.Thread != 0 && origin.Thread == own.Thread && origin != own ||
		origin.Kind == control.KindSupervisor && origin.Presence == ReminderDestinationPresent && reminderDestinationLive(origin.State) &&
			(own.Presence == ReminderDestinationNoOwn || origin.Thread != own.Thread) {
		return ReminderDestination{}
	}
	if origin.Presence == ReminderDestinationPresent && reminderDestinationLive(origin.State) {
		return ReminderDestination{Thread: origin.Thread, Disposition: ReminderDestinationOrigin}
	}
	if own.Presence == ReminderDestinationNoOwn {
		return ReminderDestination{Disposition: ReminderDestinationNone}
	}
	return ReminderDestination{Thread: own.Thread, Disposition: ReminderDestinationOwn}
}

func validReminderDestinationFact(f ReminderDestinationFact, own bool) bool {
	switch f.Presence {
	case ReminderDestinationLegacy:
		return !own && f.Thread == 0 && f.Kind == "" && f.State == ""
	case ReminderDestinationGone:
		return !own && f.Thread > 0 && f.Kind == "" && f.State == ""
	case ReminderDestinationNoOwn:
		return own && f.Thread == 0 && f.Kind == "" && f.State == ""
	case ReminderDestinationPresent:
		if f.Thread <= 0 || f.Kind != control.KindSupervisor && (own || f.Kind != control.KindConversation) {
			return false
		}
		if own {
			return reminderDestinationLive(f.State)
		}
		return reminderDestinationLive(f.State) || f.State == control.Closed || f.State == control.Failed || f.State == control.Removed
	default:
		return false
	}
}

func reminderDestinationLive(state control.State) bool {
	switch state {
	case control.Creating, control.Idle, control.Running, control.Waiting, control.Asleep:
		return true
	default:
		return false
	}
}
