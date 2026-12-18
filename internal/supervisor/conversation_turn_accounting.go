package supervisor

import (
	"errors"

	"github.com/yousan/hataori/internal/control"
)

// conversationTurnStart identifies a normalized turn, including the session:
// turn numbers can repeat when a thread gets a replacement session. Scope and
// kind must come from authoritative thread records, not input text.
type conversationTurnStart struct {
	Scope   string
	Thread  control.ThreadID
	Kind    control.ThreadKind
	Session int64
	Turn    int64
}

type conversationTurnOrigin uint8

const (
	conversationOriginUnknown conversationTurnOrigin = iota
	conversationOriginPersonMessage
	conversationOriginWake
)

// conversationTurnOriginFact binds an explicit start reason to the exact turn.
// The caller establishes that a person's message or a daemon wake started it;
// neither a key's spelling nor the session's current input proves this fact.
type conversationTurnOriginFact struct {
	Start  conversationTurnStart
	Origin conversationTurnOrigin
}

type conversationHourlyAccounting uint8

const (
	conversationHourlyUnresolved conversationHourlyAccounting = iota
	conversationHourlyCount
	conversationHourlyExempt
)

type conversationTurnAccounting struct {
	Hourly      conversationHourlyAccounting
	DailyTokens bool
}

// classifyConversationTurn is an unwired classification helper for own and
// conversation turns only. The caller supplies all origin facts for exactly
// this start, retaining conflicting facts rather than picking a convenient one.
// Identical repeated facts are harmless. The caller owns deduplication of starts
// and selection of usage windows; this helper performs no counting or admission.
//
// DailyTokens denotes eligibility for ordinary token accounting, independent of
// hourly classification. It sets no token weight and never waives daily usage.
// An error leaves Hourly unresolved, NEVER exempt: callers must refuse to use
// that result as an hourly budget decision. Unsupported kinds, including look-up
// and terminal starts, have no policy here.
func classifyConversationTurn(scope string, start conversationTurnStart, origins []conversationTurnOriginFact) (conversationTurnAccounting, error) {
	var out conversationTurnAccounting
	if scope == "" || start.Scope != scope || start.Thread <= 0 || start.Session <= 0 || start.Turn <= 0 {
		return out, errors.New("conversation turn accounting: invalid or out-of-scope start")
	}
	if start.Kind != control.KindSupervisor && start.Kind != control.KindConversation {
		return out, errors.New("conversation turn accounting: unsupported thread kind")
	}
	out.DailyTokens = true
	if len(origins) == 0 {
		return out, errors.New("conversation turn accounting: missing start origin")
	}
	origin := origins[0].Origin
	for _, fact := range origins {
		if fact.Start != start || fact.Origin != origin ||
			(fact.Origin != conversationOriginPersonMessage && fact.Origin != conversationOriginWake) {
			return out, errors.New("conversation turn accounting: unknown, conflicting or mismatched start origin")
		}
	}
	out.Hourly = conversationHourlyCount
	if start.Kind == control.KindConversation && origin == conversationOriginPersonMessage {
		out.Hourly = conversationHourlyExempt
	}
	return out, nil
}
