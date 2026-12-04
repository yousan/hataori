package supervisor

import (
	"fmt"
	"strings"
	"time"
)

// ReminderOriginProvenance is the caller-supplied, normalized provenance of
// the turn that set a reminder. It is not the current conversation's mark.
type ReminderOriginProvenance uint8

const (
	ReminderOriginUnknown ReminderOriginProvenance = iota
	ReminderOriginClean
	ReminderOriginMarked
)

// ReminderListEntry is listing data only, deliberately distinct from Reminder
// and the due-wake input. It retains no source reminder or provenance metadata.
type ReminderListEntry struct {
	Number int64     `json:"number"`
	Due    time.Time `json:"due"`
	Note   string    `json:"note,omitempty"`
}

// ProjectReminderList projects an already scope-authorized reminder for a list.
// The caller must obtain durable originating-turn provenance; a replacement,
// an own-thread reader or a clean current conversation cannot make it clean.
// Unknown (including invalid) provenance withholds the note. This unwired helper
// neither authorizes access nor supplies due-delivery text or changes any mark.
func ProjectReminderList(r Reminder, origin ReminderOriginProvenance) ReminderListEntry {
	// UTC retains the instant without a source-controlled location name or
	// hidden location/monotonic metadata in structured or diagnostic output.
	entry := ReminderListEntry{Number: r.Number, Due: r.Due.UTC()}
	if origin == ReminderOriginClean {
		entry.Note = r.Note
	}
	return entry
}

// String renders one list line, using the ordinary open-reminder note folding.
// A restricted entry has no note, placeholder or source-title annotation.
func (e ReminderListEntry) String() string {
	line := fmt.Sprintf("- %d, due %s", e.Number, dueTime(e.Due))
	if e.Note != "" {
		line += ": " + strings.Join(strings.Fields(noteLines.Replace(e.Note)), " ")
	}
	return line + "\n"
}
