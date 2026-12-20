package supervisor

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// These are normalized-policy fixtures, not service/agent output captures.
func TestReminderListProjectionRestricted(t *testing.T) {
	const note = "private-note-marker\nprivate-source-title-marker"
	const location = "private-location-title-marker"
	due := time.Date(2026, 6, 12, 3, 4, 5, 123456789, time.FixedZone(location, 9*60*60))
	r := Reminder{Number: 47, Due: due, Note: note}
	before := r
	// Every value except explicitly clean must fail closed, including future
	// enum values. There is deliberately no reader/current-conversation input.
	for n := 0; n < 256; n++ {
		origin := ReminderOriginProvenance(n)
		if origin == ReminderOriginClean {
			continue
		}
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			got := ProjectReminderList(r, origin)
			want := ReminderListEntry{Number: r.Number, Due: due.UTC()}
			// Compare all fields, including any hidden fields a later edit adds.
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("restricted projection retained extra data: %#v", got)
			}
			if got.Due.Location() != time.UTC || !got.Due.Equal(due) {
				t.Fatalf("due instant/location changed incorrectly: %#v", got.Due)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if len(fields) != 2 || fields["number"] == nil || fields["due"] == nil {
				t.Fatalf("restricted JSON must contain only number and due: %s", encoded)
			}
			wantJSON := `{"number":47,"due":"2026-06-11T18:04:05.123456789Z"}`
			if string(encoded) != wantJSON {
				t.Fatalf("JSON = %s, want %s", encoded, wantJSON)
			}
			wantLine := "- 47, due 2026-06-11 18:04 UTC\n"
			if got.String() != wantLine {
				t.Fatalf("line = %q, want %q", got.String(), wantLine)
			}
			for _, rendered := range []string{got.String(), string(encoded), fmt.Sprint(got), fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got)} {
				for _, marker := range []string{"private-note-marker", "private-source-title-marker", location} {
					if strings.Contains(rendered, marker) {
						t.Fatalf("restricted rendering leaked %q: %q", marker, rendered)
					}
				}
			}
		})
	}
	if !reflect.DeepEqual(r, before) {
		t.Fatal("projection changed the source reminder")
	}
}

func TestReminderListProjectionClean(t *testing.T) {
	r := Reminder{
		Number:     29,
		Due:        time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC),
		listOrigin: ReminderOriginClean,
		Note:       "ordinary-note-marker\r\n second\u2028line\tend ",
	}
	got := ProjectReminderList(r, ReminderOriginClean)
	if got.Note != r.Note || got.Number != r.Number || !got.Due.Equal(r.Due) {
		t.Fatalf("clean reminder lost ordinary listing data: %#v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ReminderListEntry
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, got) {
		t.Fatalf("clean JSON lost data: %#v", decoded)
	}
	line := "- 29, due 2026-07-02 09:00 UTC: ordinary-note-marker second line end\n"
	if got.String() != line || OpenReminders([]Reminder{r}, nil) != "\nOpen reminders:\n"+line {
		t.Fatalf("clean listing changed note folding: %q", got.String())
	}
}

func TestReminderListProjectionRetainsOriginFact(t *testing.T) {
	// A retained marked reminder can be listed in its own thread after that
	// thread's conversation is replaced. Only its originating turn is relevant;
	// interleaving a later clean reminder cannot change the retained fact.
	r := Reminder{Number: 15, Due: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), Note: "retained-origin-marker"}
	marked := ProjectReminderList(r, ReminderOriginMarked)
	clean := ProjectReminderList(r, ReminderOriginClean)
	unknown := ProjectReminderList(r, ReminderOriginUnknown)
	again := ProjectReminderList(r, ReminderOriginMarked)
	if !reflect.DeepEqual(again, marked) || marked.Note != "" || unknown.Note != "" || clean.Note != r.Note {
		t.Fatal("interleaved projections changed originating-turn policy")
	}
	// Even an overdue entry is only listing data, never a due-wake Reminder.
	if reflect.TypeOf(marked) == reflect.TypeOf(r) {
		t.Fatal("list projection returned a due-delivery input")
	}
	if RemindersNamed(marked.String()) != nil || strings.Contains(marked.String(), "late") {
		t.Fatalf("list projection produced due-delivery text: %q", marked.String())
	}
	r.Note = "changed-source-marker"
	if clean.Note != "retained-origin-marker" || marked.Note != "" {
		t.Fatal("projection retained a mutable source reminder")
	}
}
