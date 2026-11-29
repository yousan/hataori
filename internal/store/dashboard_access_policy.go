package store

import (
	"sort"
	"time"
)

const (
	AccessRequesterWindow  = 10 * time.Minute
	AccessOwnerSpacing     = 30 * time.Second
	AccessOwnerWindow      = time.Hour
	AccessOwnerLimit       = 20
	AccessAttemptLimit     = 3
	AccessQueuePerIdentity = 8
	AccessQueueGlobal      = 256
)

// AccessNoticeAttempt stores non-secret delivery evidence, never message text,
// links, credentials or surface response handles. Sending is deliberately
// ambiguous after a crash: it cannot be retried as if delivery never happened.
type AccessNoticeAttempt struct {
	ID                                  int64
	Reference, Identity, Owner, Outcome string
	At                                  time.Time
}

type AccessNoticeDisposition struct {
	Attempts    int
	LastOutcome string
	State       string
	RetryAt     time.Time
	Send        bool
}

// AccessNoticePolicy is shared by status and transactional notice admission.
// Rate windows count attempted sends, including failures; retries are explicit
// authenticated resume operations. An uncertain delivery is never auto-repeated.
func AccessNoticePolicy(now time.Time, reference, identity, owner string, attempts []AccessNoticeAttempt) AccessNoticeDisposition {
	var next time.Time
	var own []time.Time
	tries := 0
	lastOutcome := ""
	result := func(state string, send bool, at time.Time) AccessNoticeDisposition {
		return AccessNoticeDisposition{State: state, Send: send, RetryAt: at, Attempts: tries, LastOutcome: lastOutcome}
	}
	advance := func(t time.Time) {
		if t.After(next) {
			next = t
		}
	}
	for _, a := range attempts {
		if a.Reference == reference {
			tries++
			lastOutcome = a.Outcome
			switch a.Outcome {
			case "delivered":
				return result("delivered", false, time.Time{})
			case "sending", "delivery_unknown":
				return result("delivery_unknown", false, time.Time{})
			}
			advance(a.At.Add(time.Duration(tries) * 5 * time.Minute))
		}
		if a.Identity == identity {
			advance(a.At.Add(AccessRequesterWindow))
		}
		if a.Owner == owner {
			advance(a.At.Add(AccessOwnerSpacing))
			if a.At.Add(AccessOwnerWindow).After(now) {
				own = append(own, a.At)
			}
		}
	}
	if tries >= AccessAttemptLimit {
		return result("retry_exhausted", false, time.Time{})
	}
	if len(own) >= AccessOwnerLimit {
		sort.Slice(own, func(i, j int) bool { return own[i].Before(own[j]) })
		advance(own[len(own)-AccessOwnerLimit].Add(AccessOwnerWindow))
	}
	if next.After(now) {
		return result("deferred", false, next)
	}
	return result("queued", true, time.Time{})
}
