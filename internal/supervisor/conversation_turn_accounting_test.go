package supervisor

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These tests supply normalized policy facts, not captured service/agent output.
func TestConversationTurnAccountingTwentyPersonTurnsAndWakes(t *testing.T) {
	var hourly, daily int
	check := func(start conversationTurnStart, origin conversationTurnOrigin, want conversationHourlyAccounting) {
		t.Helper()
		facts := []conversationTurnOriginFact{{Start: start, Origin: origin}}
		got, err := classifyConversationTurn("scope-a", start, facts)
		if err != nil || got.Hourly != want || !got.DailyTokens {
			t.Fatalf("start=%+v origin=%v: got %+v, %v; want hourly=%v and daily tokens", start, origin, got, err, want)
		}
		if got.Hourly == conversationHourlyCount {
			hourly++
		}
		if got.DailyTokens {
			daily++
		}
	}
	for turn := int64(1); turn <= 20; turn++ {
		check(conversationTurnStart{"scope-a", 10, control.KindConversation, 100, turn}, conversationOriginPersonMessage, conversationHourlyExempt)
	}
	check(conversationTurnStart{"scope-a", 10, control.KindConversation, 100, 21}, conversationOriginWake, conversationHourlyCount)
	check(conversationTurnStart{"scope-a", 11, control.KindSupervisor, 101, 1}, conversationOriginWake, conversationHourlyCount)
	check(conversationTurnStart{"scope-a", 11, control.KindSupervisor, 101, 2}, conversationOriginPersonMessage, conversationHourlyCount)
	if hourly != 3 || daily != 23 {
		t.Fatalf("hourly=%d daily=%d; want 3 hourly turns and all 23 eligible for daily tokens", hourly, daily)
	}
}

func TestConversationTurnAccountingSameTurnDistinctSessions(t *testing.T) {
	person := conversationTurnStart{"scope-a", 10, control.KindConversation, 100, 1}
	wake := person
	wake.Session = 101
	personFact := conversationTurnOriginFact{person, conversationOriginPersonMessage}
	wakeFact := conversationTurnOriginFact{wake, conversationOriginWake}
	for _, tc := range []struct {
		start conversationTurnStart
		fact  conversationTurnOriginFact
		want  conversationHourlyAccounting
	}{
		{person, personFact, conversationHourlyExempt},
		{wake, wakeFact, conversationHourlyCount},
	} {
		got, err := classifyConversationTurn("scope-a", tc.start, []conversationTurnOriginFact{tc.fact})
		if err != nil || got != (conversationTurnAccounting{tc.want, true}) {
			t.Fatalf("separate session: %+v, %v", got, err)
		}
	}
	// A prior session's human start cannot exempt a wake reusing turn 1.
	for _, facts := range [][]conversationTurnOriginFact{{personFact}, {personFact, wakeFact}, {wakeFact, personFact}} {
		got, err := classifyConversationTurn("scope-a", wake, facts)
		if err == nil || got != (conversationTurnAccounting{conversationHourlyUnresolved, true}) {
			t.Fatalf("session mismatch: %+v, %v", got, err)
		}
	}
}

func TestConversationTurnAccountingUnresolvedOrigins(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		start := conversationTurnStart{"scope-a", 10, kind, 100, 1}
		person := conversationTurnOriginFact{start, conversationOriginPersonMessage}
		wake := conversationTurnOriginFact{start, conversationOriginWake}
		unknown := conversationTurnOriginFact{start, conversationOriginUnknown}
		future := conversationTurnOriginFact{start, 255}
		for name, facts := range map[string][]conversationTurnOriginFact{
			"missing": nil, "unknown": {unknown}, "future": {future},
			"conflict": {person, wake}, "reverse conflict": {wake, person},
			"known then unknown": {person, unknown}, "unknown then known": {unknown, person},
			"known then future": {person, future},
		} {
			t.Run(fmt.Sprintf("%s/%s", kind, name), func(t *testing.T) {
				got, err := classifyConversationTurn("scope-a", start, facts)
				if err == nil || got != (conversationTurnAccounting{conversationHourlyUnresolved, true}) {
					t.Fatalf("unresolved origin lost daily eligibility or resolved hourly: %+v, %v", got, err)
				}
			})
		}
		for _, origin := range []conversationTurnOrigin{conversationOriginPersonMessage, conversationOriginWake} {
			fact := conversationTurnOriginFact{start, origin}
			facts := []conversationTurnOriginFact{fact, fact}
			before := slices.Clone(facts)
			got, err := classifyConversationTurn("scope-a", start, facts)
			want := conversationHourlyCount
			if kind == control.KindConversation && origin == conversationOriginPersonMessage {
				want = conversationHourlyExempt
			}
			if err != nil || got != (conversationTurnAccounting{want, true}) || !reflect.DeepEqual(facts, before) {
				t.Fatalf("repeated origin or input mutation: %+v, %v", got, err)
			}
		}
	}
}

func TestConversationTurnAccountingScopeKindAndIdentity(t *testing.T) {
	start := conversationTurnStart{"scope-a", 10, control.KindConversation, 100, 1}
	mutations := map[string]func(*conversationTurnStart){
		"scope":            func(s *conversationTurnStart) { s.Scope = "scope-b" },
		"empty scope":      func(s *conversationTurnStart) { s.Scope = "" },
		"thread":           func(s *conversationTurnStart) { s.Thread++ },
		"zero thread":      func(s *conversationTurnStart) { s.Thread = 0 },
		"negative thread":  func(s *conversationTurnStart) { s.Thread = -1 },
		"session":          func(s *conversationTurnStart) { s.Session++ },
		"zero session":     func(s *conversationTurnStart) { s.Session = 0 },
		"negative session": func(s *conversationTurnStart) { s.Session = -1 },
		"turn":             func(s *conversationTurnStart) { s.Turn++ },
		"zero turn":        func(s *conversationTurnStart) { s.Turn = 0 },
		"negative turn":    func(s *conversationTurnStart) { s.Turn = -1 },
		"own kind":         func(s *conversationTurnStart) { s.Kind = control.KindSupervisor },
		"ordinary kind":    func(s *conversationTurnStart) { s.Kind = control.KindOrdinary },
		"lookup kind":      func(s *conversationTurnStart) { s.Kind = control.KindLookup },
		"empty kind":       func(s *conversationTurnStart) { s.Kind = "" },
		"unknown kind":     func(s *conversationTurnStart) { s.Kind = "future-kind" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			other := start
			mutate(&other)
			wrong := conversationTurnOriginFact{other, conversationOriginPersonMessage}
			right := conversationTurnOriginFact{start, conversationOriginPersonMessage}
			for _, facts := range [][]conversationTurnOriginFact{{wrong}, {right, wrong}, {wrong, right}} {
				got, err := classifyConversationTurn("scope-a", start, facts)
				if err == nil || got != (conversationTurnAccounting{conversationHourlyUnresolved, true}) {
					t.Fatalf("mismatched origin: %+v, %v", got, err)
				}
			}
		})
	}
	for name, mutate := range mutations {
		t.Run("start/"+name, func(t *testing.T) {
			other := start
			mutate(&other)
			if other.Scope == "scope-a" && other.Thread > 0 && other.Session > 0 && other.Turn > 0 &&
				(other.Kind == control.KindSupervisor || other.Kind == control.KindConversation) {
				return // Valid different turns are covered above; these are invalid targets.
			}
			got, err := classifyConversationTurn("scope-a", other, []conversationTurnOriginFact{{other, conversationOriginPersonMessage}})
			if err == nil || got != (conversationTurnAccounting{}) {
				t.Fatalf("invalid start: %+v, %v", got, err)
			}
		})
	}
	got, err := classifyConversationTurn("", start, []conversationTurnOriginFact{{start, conversationOriginPersonMessage}})
	if err == nil || got != (conversationTurnAccounting{}) {
		t.Fatalf("missing accounting scope: %+v, %v", got, err)
	}
}
