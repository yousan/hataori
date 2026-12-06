package supervisor

import (
	"errors"
	"reflect"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// ReferenceTextBudget is the per-source byte limit for a later renderer.
const ReferenceTextBudget = 4 * 1024

// ReferenceState describes supplied resolution facts, never an inferred lookup.
type ReferenceState uint8

const (
	ReferenceUnresolved ReferenceState = iota
	ReferenceAvailable
	ReferenceDeleted
	ReferenceUnreadable
)

// ReferenceFact is normalized evidence from one driver/account. Available facts
// require a matching Message. Other states carry no Message or OwnThread.
// OwnThread is independently known post provenance, never inferred from text,
// the chat thread ID or the current agent conversation.
type ReferenceFact struct {
	Ref       surface.MessageRef
	State     ReferenceState
	Message   *surface.HistoryMessage
	OwnThread control.ThreadID
}

// ReferenceInput contains only already supplied facts. Recent is in caller
// order; Reply resolves Trigger.ReplyTo, if supplied. No authorization is implied
// by supplying a fact. The caller must keep different drivers/accounts separate.
type ReferenceInput struct {
	Trigger surface.HistoryMessage
	Recent  []ReferenceFact
	Reply   *ReferenceFact
}

// ReferenceSource tells a renderer how to locate a source without its text.
type ReferenceSource uint8

const (
	ReferenceMessage ReferenceSource = iota
	ReferenceForward
)

// ReferenceEntry carries attribution and selection only: no body, file, preview,
// service cursor or guessed time. ForwardIndex selects a snapshot in Ref's
// Forwarded list; it is -1 for a message. A forward's Author and OwnThread are
// empty, irrespective of who forwarded it; Ref and Time attribute its containing
// post, not an inferred original message or original timestamp.
// Outside is mandatory for forwards, not a trust classification for messages.
// Message authors still need the parent's trust, quoting and mark gates.
// Withheld entries and own-thread references have no text budget.
type ReferenceEntry struct {
	Ref          surface.MessageRef
	Source       ReferenceSource
	ForwardIndex int
	State        ReferenceState
	Author       surface.Author
	Time         time.Time
	Reply        bool
	Outside      bool
	Withheld     bool
	OwnThread    control.ThreadID
	TextBudget   int
}

// PlanMessageReferences plans recent sources, an explicit reply regardless of
// age, and the trigger's forwards. It neither reads nor renders text and enables
// no delivery. A reply already in Recent occurs once, marked Reply. Conflicting
// or incomplete supplied facts refuse the whole plan; an absent reply resolution
// remains explicitly unresolved. Inputs and their backing slices are untouched.
func PlanMessageReferences(in ReferenceInput) ([]ReferenceEntry, error) {
	if !validReference(in.Trigger.Ref) {
		return nil, errors.New("reference plan: missing trigger identity")
	}
	if in.Trigger.ReplyTo != nil && !validReference(*in.Trigger.ReplyTo) {
		return nil, errors.New("reference plan: missing reply identity")
	}
	if in.Reply != nil && (in.Trigger.ReplyTo == nil || in.Reply.Ref != *in.Trigger.ReplyTo) {
		return nil, errors.New("reference plan: mismatched reply resolution")
	}
	facts := make([]ReferenceFact, 0, len(in.Recent)+1)
	seen := make(map[surface.MessageRef]int)
	add := func(f ReferenceFact) error {
		if err := validReferenceFact(f); err != nil {
			return err
		}
		if i, ok := seen[f.Ref]; ok {
			if !reflect.DeepEqual(facts[i], f) {
				return errors.New("reference plan: conflicting source facts")
			}
			return nil
		}
		seen[f.Ref] = len(facts)
		facts = append(facts, f)
		return nil
	}
	for _, f := range in.Recent {
		if err := add(f); err != nil {
			return nil, err
		}
	}
	if in.Reply != nil {
		if err := add(*in.Reply); err != nil {
			return nil, err
		}
	} else if in.Trigger.ReplyTo != nil {
		if _, ok := seen[*in.Trigger.ReplyTo]; !ok {
			if err := add(ReferenceFact{Ref: *in.Trigger.ReplyTo}); err != nil {
				return nil, err
			}
		}
	}
	var out []ReferenceEntry
	for _, f := range facts {
		e := ReferenceEntry{Ref: f.Ref, Source: ReferenceMessage, ForwardIndex: -1, State: f.State,
			Reply: in.Trigger.ReplyTo != nil && f.Ref == *in.Trigger.ReplyTo}
		if m := f.Message; m != nil {
			e.Author, e.Time = m.Author, m.Time
			switch {
			case m.Own && f.OwnThread > 0:
				e.OwnThread = f.OwnThread
			case m.Own:
				e.Withheld = true
			default:
				e.TextBudget = ReferenceTextBudget
			}
		}
		out = append(out, e)
		// Own posts are number-only or withheld, including any embedded forwards.
		if f.Message != nil && !f.Message.Own && f.Ref != in.Trigger.Ref {
			out = appendReferenceForwards(out, *f.Message)
		}
	}
	// The accepted trigger is distinct from a selected context reference. Its
	// forwards are always outside sources, even for the driver's account, and
	// occur once whether or not Recent also contains the trigger.
	if i, ok := seen[in.Trigger.Ref]; ok {
		// Different snapshots of the trigger cannot safely select forward indices.
		f := facts[i]
		if f.Message == nil || !reflect.DeepEqual(*f.Message, in.Trigger) {
			return nil, errors.New("reference plan: conflicting trigger facts")
		}
	}
	out = appendReferenceForwards(out, in.Trigger)
	return out, nil
}

func validReference(ref surface.MessageRef) bool {
	return ref.Conv.Channel != "" && ref.ID != ""
}

func validReferenceFact(f ReferenceFact) error {
	if !validReference(f.Ref) || f.OwnThread < 0 {
		return errors.New("reference plan: invalid source identity or provenance")
	}
	switch f.State {
	case ReferenceAvailable:
		if f.Message == nil || f.Message.Ref != f.Ref || f.Message.Author.ID == "" ||
			f.Message.Author.Kind < surface.Person || f.Message.Author.Kind > surface.Webhook ||
			(!f.Message.Own && f.OwnThread != 0) {
			return errors.New("reference plan: incomplete or mismatched available source")
		}
	case ReferenceUnresolved, ReferenceDeleted, ReferenceUnreadable:
		if f.Message != nil || f.OwnThread != 0 {
			return errors.New("reference plan: unavailable source carries message facts")
		}
	default:
		return errors.New("reference plan: unknown resolution state")
	}
	return nil
}

func appendReferenceForwards(out []ReferenceEntry, m surface.HistoryMessage) []ReferenceEntry {
	for i := range m.Forwarded {
		out = append(out, ReferenceEntry{Ref: m.Ref, Source: ReferenceForward, ForwardIndex: i,
			State: ReferenceAvailable, Time: m.Time, Outside: true, TextBudget: ReferenceTextBudget})
	}
	return out
}
