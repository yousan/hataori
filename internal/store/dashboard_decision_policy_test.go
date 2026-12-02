package store

import "testing"

func TestAccessDecisionTransitionCannotReplayTerminalApproval(t *testing.T) {
	for _, action := range []string{"approve", "deny", "revoke"} {
		next, changed, err := AccessDecisionTransition("pending", "pending", action)
		if err != nil || !changed || next == "pending" {
			t.Fatal("explicit initial owner decision did not transition")
		}
		if again, changed, err := AccessDecisionTransition("pending", next, action); err != nil || changed || again != next {
			t.Fatal("duplicate exact decision is not idempotent")
		}
	}
	for _, state := range []string{"denied", "revoked"} {
		if _, _, err := AccessDecisionTransition("pending", state, "approve"); err == nil {
			t.Fatal("terminal decision replay granted access")
		}
	}
	if next, changed, err := AccessDecisionTransition("pending", "approved", "revoke"); err != nil || !changed || next != "revoked" {
		t.Fatal("approved grant cannot be revoked")
	}
	for _, action := range []string{"approve", "deny", "revoke"} {
		if _, _, err := AccessDecisionTransition("superseded", "pending", action); err == nil {
			t.Fatal("superseded intent accepted decision")
		}
	}
	if _, _, err := AccessDecisionTransition("pending", "approved", "deny"); err == nil {
		t.Fatal("deny silently replaced an approval instead of explicit revoke")
	}
}
