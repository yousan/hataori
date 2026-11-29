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
	State   string
	RetryAt time.Time
	Send    bool
}

// AccessNoticePolicy is shared by status and transactional notice admission.
// Rate windows count attempted sends, including failures; retries are explicit
// authenticated resume operations. An uncertain delivery is never auto-repeated.
func AccessNoticePolicy(now time.Time, reference, identity, owner string, attempts []AccessNoticeAttempt) AccessNoticeDisposition {
	var next time.Time
	var own []time.Time
	tries := 0
	advance := func(t time.Time) {
		if t.After(next) {
			next = t
		}
	}
	for _, a := range attempts {
		if a.Reference == reference {
			tries++
			switch a.Outcome {
			case "delivered":
				return AccessNoticeDisposition{State: "delivered"}
			case "sending", "delivery_unknown":
				return AccessNoticeDisposition{State: "delivery_unknown"}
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
		return AccessNoticeDisposition{State: "retry_exhausted"}
	}
	if len(own) >= AccessOwnerLimit {
		sort.Slice(own, func(i, j int) bool { return own[i].Before(own[j]) })
		advance(own[len(own)-AccessOwnerLimit].Add(AccessOwnerWindow))
	}
	if next.After(now) {
		return AccessNoticeDisposition{State: "deferred", RetryAt: next}
	}
	return AccessNoticeDisposition{State: "queued", Send: true}
}
