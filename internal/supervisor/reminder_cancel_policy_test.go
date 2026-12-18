package supervisor

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// These fixtures are normalized policy inputs, not agent/service output captures.
func TestReminderCancelPolicy(t *testing.T) {
	caller := reminderCancelCaller{
		Scope: "scope-a", Thread: 41, Kind: control.KindConversation, CurrentOwnThread: 19,
	}
	snapshot := reminderCancelSnapshot{
		Reminder: Reminder{
			Number: 73,
			Note:   "private-note-marker\nprivate-source-title-marker",
			Due:    time.Date(2026, 12, 4, 12, 0, 0, 0, time.FixedZone("private-location-marker", 3600)),
		},
		Scope: "scope-a", OwnerThread: 41, State: reminderOpen,
	}
	tests := []struct {
		name   string
		change func(*reminderCancelCaller, *int64, *reminderCancelSnapshot)
		allow  bool
	}{
		{name: "owning conversation", allow: true},
		{name: "owning supervisor", allow: true, change: func(c *reminderCancelCaller, _ *int64, _ *reminderCancelSnapshot) {
			c.Kind = control.KindSupervisor
			c.CurrentOwnThread = c.Thread
		}},
		{name: "legacy current own thread", allow: true, change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind = control.KindSupervisor
			c.CurrentOwnThread = c.Thread
			s.OwnerThread, s.LegacyScopeOwned = 0, true
		}},
		{name: "handed-over conversation, current own thread", allow: true, change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.OwnerThread, s.OwnerHandedOver = c.Thread+1, true
		}},
		{name: "open conversation, current own thread", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.OwnerThread++
		}},
		{name: "handed-over conversation, former own thread", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind = control.KindSupervisor
			s.OwnerThread, s.OwnerHandedOver = c.Thread+1, true
		}},
		{name: "handed-over conversation, other conversation", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.OwnerThread, s.OwnerHandedOver = c.Thread+1, true
		}},
		{name: "handed-over unknown owner", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.OwnerThread, s.OwnerHandedOver = 0, true
		}},
		{name: "handed-over pending wake", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.OwnerThread, s.OwnerHandedOver, s.PendingWake = c.Thread+1, true, true
		}},
		{name: "foreign scope", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.Scope = "private-foreign-scope-marker"
		}},
		{name: "foreign owner", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.OwnerThread++
		}},
		{name: "unknown owner", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.OwnerThread = 0
		}},
		{name: "invalid owner", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.OwnerThread = -1
		}},
		{name: "pending wake", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.PendingWake = true
		}},
		{name: "already given", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.State = reminderGiven
		}},
		{name: "already cancelled", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.State = reminderCancelled
		}},
		{name: "unknown state", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.State = ""
		}},
		{name: "invalid state", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.State = "private-state-marker"
		}},
		{name: "wrong snapshot number", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.Reminder.Number++
		}},
		{name: "zero number", change: func(_ *reminderCancelCaller, n *int64, s *reminderCancelSnapshot) {
			*n, s.Reminder.Number = 0, 0
		}},
		{name: "negative number", change: func(_ *reminderCancelCaller, n *int64, s *reminderCancelSnapshot) {
			*n, s.Reminder.Number = -1, -1
		}},
		{name: "missing caller scope", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Scope, s.Scope = "", ""
		}},
		{name: "missing caller thread", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Thread, s.OwnerThread = 0, 0
		}},
		{name: "invalid caller thread", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Thread, s.OwnerThread = -1, -1
		}},
		{name: "ordinary caller", change: func(c *reminderCancelCaller, _ *int64, _ *reminderCancelSnapshot) {
			c.Kind = control.KindOrdinary
		}},
		{name: "lookup caller", change: func(c *reminderCancelCaller, _ *int64, _ *reminderCancelSnapshot) {
			c.Kind = control.KindLookup
		}},
		{name: "unknown caller kind", change: func(c *reminderCancelCaller, _ *int64, _ *reminderCancelSnapshot) {
			c.Kind = ""
		}},
		{name: "invalid caller kind", change: func(c *reminderCancelCaller, _ *int64, _ *reminderCancelSnapshot) {
			c.Kind = "private-kind-marker"
		}},
		{name: "legacy conversation", change: func(_ *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			s.OwnerThread, s.LegacyScopeOwned = 0, true
		}},
		{name: "legacy conversation with matching own ID", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.CurrentOwnThread = c.Thread
			s.OwnerThread, s.LegacyScopeOwned = 0, true
		}},
		{name: "legacy former own thread", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind = control.KindSupervisor
			s.OwnerThread, s.LegacyScopeOwned = 0, true
		}},
		{name: "legacy unknown own thread", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, 0
			s.OwnerThread, s.LegacyScopeOwned = 0, true
		}},
		{name: "legacy contradictory owner", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.LegacyScopeOwned = true
		}},
		{name: "legacy foreign scope", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.OwnerThread, s.LegacyScopeOwned, s.Scope = 0, true, "private-foreign-scope-marker"
		}},
		{name: "legacy pending wake", change: func(c *reminderCancelCaller, _ *int64, s *reminderCancelSnapshot) {
			c.Kind, c.CurrentOwnThread = control.KindSupervisor, c.Thread
			s.OwnerThread, s.LegacyScopeOwned, s.PendingWake = 0, true, true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, n, s := caller, snapshot.Reminder.Number, snapshot
			if tt.change != nil {
				tt.change(&c, &n, &s)
			}
			before := s
			got, err := assessReminderCancellation(c, n, &s)
			checkReminderCancelResult(t, got, err, n, tt.allow)
			if !reflect.DeepEqual(before, s) {
				t.Fatal("policy changed the snapshot")
			}
		})
	}
	t.Run("missing reminder", func(t *testing.T) {
		got, err := assessReminderCancellation(caller, snapshot.Reminder.Number, nil)
		checkReminderCancelResult(t, got, err, snapshot.Reminder.Number, false)
	})
}

func checkReminderCancelResult(t *testing.T, got reminderCancelEligibility, err error, number int64, allow bool) {
	t.Helper()
	want := reminderCancelEligibility{}
	if allow {
		want.Number = number
		if err != nil {
			t.Fatalf("eligible reminder refused: %v", err)
		}
	} else if err != errReminderCancelIneligible || err.Error() != "remind: reminder is not eligible for cancellation" {
		t.Fatalf("refusal must be indistinguishable: %v", err)
	}
	// Deep comparison also checks hidden fields that a later edit might add.
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
	encoded, marshalErr := json.Marshal(got)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if string(encoded) != fmt.Sprintf(`{"number":%d}`, want.Number) {
		t.Fatalf("result retained additional JSON fields: %s", encoded)
	}
	for _, rendered := range []string{
		string(encoded), fmt.Sprint(got), fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got),
		fmt.Sprint(err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err),
	} {
		for _, marker := range []string{
			"private-note-marker", "private-source-title-marker", "private-location-marker",
			"private-foreign-scope-marker", "private-state-marker", "private-kind-marker",
		} {
			if strings.Contains(rendered, marker) {
				t.Fatalf("result/error leaked %q: %q", marker, rendered)
			}
		}
	}
}
