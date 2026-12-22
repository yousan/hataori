package supervisor

import (
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These fixtures are caller-normalized policy facts, not agent/service output.
func TestReminderDestinationScopeAndConversations(t *testing.T) {
	for _, scope := range []string{"scope-a", "scope-b"} {
		own := ReminderDestinationFact{scope, 1, control.KindSupervisor, control.Idle, ReminderDestinationPresent}
		for _, thread := range []control.ThreadID{2, 3} {
			origin := ReminderDestinationFact{scope, thread, control.KindConversation, control.Asleep, ReminderDestinationPresent}
			want := ReminderDestination{thread, ReminderDestinationOrigin}
			if got := SelectReminderDestination(scope, origin, own); got != want {
				t.Fatalf("%s conversation %d: got %+v, want %+v", scope, thread, got, want)
			}
			otherScope := "other-" + scope
			badOrigin, badOwn := origin, own
			badOrigin.Scope, badOwn.Scope = otherScope, otherScope
			for _, pair := range [][2]ReminderDestinationFact{{badOrigin, own}, {origin, badOwn}, {badOrigin, badOwn}} {
				if got := SelectReminderDestination(scope, pair[0], pair[1]); got != (ReminderDestination{}) {
					t.Fatalf("cross-scope facts selected a destination: %+v", got)
				}
			}
		}
	}
}

func TestReminderDestinationFallback(t *testing.T) {
	own := ReminderDestinationFact{"scope", 10, control.KindSupervisor, control.Idle, ReminderDestinationPresent}
	noOwn := ReminderDestinationFact{Scope: "scope", Presence: ReminderDestinationNoOwn}
	origins := []ReminderDestinationFact{
		{Scope: "scope", Presence: ReminderDestinationLegacy},
		{Scope: "scope", Thread: 20, Presence: ReminderDestinationGone},
	}
	for _, state := range []control.State{control.Closed, control.Failed, control.Removed} {
		for _, kind := range []control.ThreadKind{control.KindConversation, control.KindSupervisor} {
			origins = append(origins, ReminderDestinationFact{"scope", 20, kind, state, ReminderDestinationPresent})
		}
	}
	for _, origin := range origins {
		if got := SelectReminderDestination("scope", origin, own); got != (ReminderDestination{10, ReminderDestinationOwn}) {
			t.Fatalf("fallback from %+v: %+v", origin, got)
		}
		if got := SelectReminderDestination("scope", origin, noOwn); got != (ReminderDestination{Disposition: ReminderDestinationNone}) {
			t.Fatalf("no own thread for %+v: %+v", origin, got)
		}
	}
}

func TestReminderDestinationLiveIdentityIsNotReadiness(t *testing.T) {
	for _, state := range []control.State{control.Creating, control.Idle, control.Running, control.Waiting, control.Asleep} {
		own := ReminderDestinationFact{"scope", 1, control.KindSupervisor, state, ReminderDestinationPresent}
		origin := ReminderDestinationFact{"scope", 2, control.KindConversation, state, ReminderDestinationPresent}
		for _, fallback := range []ReminderDestinationFact{own, {Scope: "scope", Presence: ReminderDestinationNoOwn}} {
			if got := SelectReminderDestination("scope", origin, fallback); got != (ReminderDestination{2, ReminderDestinationOrigin}) {
				t.Fatalf("live origin %s: %+v", state, got)
			}
		}
		if got := SelectReminderDestination("scope", own, own); got != (ReminderDestination{1, ReminderDestinationOrigin}) {
			t.Fatalf("own origin %s: %+v", state, got)
		}
		legacy := ReminderDestinationFact{Scope: "scope", Presence: ReminderDestinationLegacy}
		if got := SelectReminderDestination("scope", legacy, own); got != (ReminderDestination{1, ReminderDestinationOwn}) {
			t.Fatalf("live fallback %s: %+v", state, got)
		}
	}
}

func TestReminderDestinationRefusesUncertainFacts(t *testing.T) {
	origin := ReminderDestinationFact{"scope", 2, control.KindConversation, control.Idle, ReminderDestinationPresent}
	own := ReminderDestinationFact{"scope", 1, control.KindSupervisor, control.Idle, ReminderDestinationPresent}
	type refusalCase struct {
		name, scope string
		origin, own ReminderDestinationFact
	}
	cases := []refusalCase{
		{"empty scope", "", origin, own},
		{"missing origin", "scope", ReminderDestinationFact{}, own},
		{"missing own", "scope", origin, ReminderDestinationFact{}},
	}
	originChanges := []struct {
		name   string
		change func(*ReminderDestinationFact)
	}{
		{"unknown presence", func(f *ReminderDestinationFact) { f.Presence = ReminderDestinationUnknown }},
		{"unknown state", func(f *ReminderDestinationFact) { f.State = "" }},
		{"future state", func(f *ReminderDestinationFact) { f.State = "future" }},
		{"ordinary", func(f *ReminderDestinationFact) { f.Kind = control.KindOrdinary }},
		{"lookup", func(f *ReminderDestinationFact) { f.Kind = control.KindLookup }},
		{"unknown kind", func(f *ReminderDestinationFact) { f.Kind = "" }},
		{"missing ID", func(f *ReminderDestinationFact) { f.Thread = 0 }},
		{"negative ID", func(f *ReminderDestinationFact) { f.Thread = -1 }},
		{"legacy with thread fields", func(f *ReminderDestinationFact) { f.Presence = ReminderDestinationLegacy }},
		{"gone with lifecycle", func(f *ReminderDestinationFact) { f.Presence = ReminderDestinationGone }},
		{"no-own used as origin", func(f *ReminderDestinationFact) {
			*f = ReminderDestinationFact{Scope: "scope", Presence: ReminderDestinationNoOwn}
		}},
		{"same ID different kind", func(f *ReminderDestinationFact) { f.Thread = own.Thread }},
		{"same ID different state", func(f *ReminderDestinationFact) { *f = own; f.State = control.Asleep }},
		{"same ID gone", func(f *ReminderDestinationFact) {
			*f = ReminderDestinationFact{Scope: "scope", Thread: own.Thread, Presence: ReminderDestinationGone}
		}},
		{"two live own threads", func(f *ReminderDestinationFact) { f.Kind = control.KindSupervisor }},
	}
	for _, change := range originChanges {
		bad := origin
		change.change(&bad)
		cases = append(cases, refusalCase{change.name, "scope", bad, own})
	}
	for _, state := range []control.State{"", "future", control.Closed, control.Failed, control.Removed} {
		bad := own
		bad.State = state
		cases = append(cases, refusalCase{"own state " + string(state), "scope", origin, bad})
	}
	for _, bad := range []ReminderDestinationFact{
		{Scope: "scope"},
		{Scope: "scope", Presence: ReminderDestinationLegacy},
		{Scope: "scope", Thread: 1, Presence: ReminderDestinationGone},
		{Scope: "scope", Thread: 1, Presence: ReminderDestinationNoOwn},
		{"scope", 1, control.KindConversation, control.Idle, ReminderDestinationPresent},
		{"scope", 1, control.KindLookup, control.Idle, ReminderDestinationPresent},
		{"scope", 0, control.KindSupervisor, control.Idle, ReminderDestinationPresent},
	} {
		cases = append(cases, refusalCase{"invalid own", "scope", origin, bad})
	}
	for n := 5; n < 256; n++ {
		badOrigin, badOwn := origin, own
		badOrigin.Presence, badOwn.Presence = ReminderDestinationPresence(n), ReminderDestinationPresence(n)
		cases = append(cases,
			refusalCase{"future origin presence", "scope", badOrigin, own},
			refusalCase{"future own presence", "scope", origin, badOwn})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SelectReminderDestination(tc.scope, tc.origin, tc.own); got != (ReminderDestination{}) {
				t.Fatalf("uncertain facts selected a destination: %+v", got)
			}
		})
	}
	noOwn := ReminderDestinationFact{Scope: "scope", Presence: ReminderDestinationNoOwn}
	if got := SelectReminderDestination("scope", own, noOwn); got != (ReminderDestination{}) {
		t.Fatalf("own origin contradicts no-own: %+v", got)
	}
}

func TestReminderDestinationResultContainsOnlyIdentityAndDisposition(t *testing.T) {
	typ := reflect.TypeOf(ReminderDestination{})
	if typ.NumField() != 2 || typ.Field(0).Name != "Thread" || typ.Field(0).Type != reflect.TypeOf(control.ThreadID(0)) ||
		typ.Field(1).Name != "Disposition" || typ.Field(1).Type != reflect.TypeOf(ReminderDestinationDisposition(0)) {
		t.Fatal("destination must contain identity/disposition only")
	}
}
