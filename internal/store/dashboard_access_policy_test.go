package store

import (
	"testing"
	"time"
)

func TestAccessNoticePolicyBoundsRetriesAndNeverRepeatsUncertainDelivery(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, outcome := range []string{"delivered", "sending", "delivery_unknown"} {
		got := AccessNoticePolicy(now, "ref", "chat:member", "owner", []AccessNoticeAttempt{{Reference: "ref", Identity: "chat:member", Owner: "owner", Outcome: outcome, At: now.Add(-time.Hour)}})
		if got.Send || got.State == "queued" || got.State == "deferred" {
			t.Fatal("confirmed/uncertain delivery was repeated")
		}
	}
	attempts := []AccessNoticeAttempt{{Reference: "ref", Identity: "chat:member", Owner: "owner", Outcome: "not_delivered", At: now}}
	got := AccessNoticePolicy(now, "ref", "chat:member", "owner", attempts)
	if got.Send || got.State != "deferred" || !got.RetryAt.Equal(now.Add(10*time.Minute)) {
		t.Fatal("per-requester window not enforced")
	}
	if got := AccessNoticePolicy(now.Add(10*time.Minute), "ref", "chat:member", "owner", attempts); !got.Send {
		t.Fatal("eligible known failure cannot resume")
	}
	for i := 1; i < AccessAttemptLimit; i++ {
		attempts = append(attempts, AccessNoticeAttempt{Reference: "ref", Outcome: "not_delivered", At: now.Add(time.Duration(i) * time.Hour)})
	}
	if got := AccessNoticePolicy(now.Add(24*time.Hour), "ref", "chat:member", "owner", attempts); got.Send || got.State != "retry_exhausted" {
		t.Fatal("retry exhaustion was not explicit")
	}
}
func TestAccessNoticePolicyUsesDistinctIdentityAndFiniteOwnerWindows(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	attempts := []AccessNoticeAttempt{{Reference: "other", Identity: "chat:member", Owner: "owner", Outcome: "delivered", At: now}}
	if AccessNoticePolicy(now, "new-scope", "chat:member", "owner", attempts).Send {
		t.Fatal("scope change bypassed requester rate limit")
	}
	if AccessNoticePolicy(now, "new", "chat:other", "owner", attempts).Send {
		t.Fatal("distinct identity bypassed owner spacing")
	}
	if !AccessNoticePolicy(now.Add(30*time.Second), "new", "chat:other", "owner", attempts).Send {
		t.Fatal("distinct identity was silently merged")
	}
	attempts = nil
	for i := 0; i < AccessOwnerLimit; i++ {
		attempts = append(attempts, AccessNoticeAttempt{Reference: "other", Identity: "other", Owner: "owner", Outcome: "not_delivered", At: now.Add(time.Duration(i) * 30 * time.Second)})
	}
	got := AccessNoticePolicy(now.Add(20*time.Minute), "new", "chat:other", "owner", attempts)
	if got.Send || got.State != "deferred" || !got.RetryAt.Equal(now.Add(time.Hour)) {
		t.Fatal("owner hourly cap not enforced")
	}
	if !AccessNoticePolicy(now.Add(time.Hour), "new", "chat:other", "owner", attempts).Send {
		t.Fatal("expired owner window did not reopen")
	}
}
