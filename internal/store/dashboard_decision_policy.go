package store

import "errors"

var ErrAccessDecision = errors.New("dashboard access: decision is stale or not applicable")

// AccessDecisionTransition is terminal after deny/revoke. Replaying an old
// approval cannot reactivate it; a new intent needs a new explicit decision.
func AccessDecisionTransition(state, current, action string) (next string, changed bool, err error) {
	if state != "pending" {
		return "", false, ErrAccessDecision
	}
	var target string
	switch action {
	case "approve":
		target = "approved"
	case "deny":
		target = "denied"
	case "revoke":
		target = "revoked"
	default:
		return "", false, ErrAccessDecision
	}
	if current == target {
		return current, false, nil
	}
	if current == "denied" || current == "revoked" || (current == "approved" && action != "revoke") {
		return "", false, ErrAccessDecision
	}
	if current != "pending" && current != "approved" {
		return "", false, ErrAccessDecision
	}
	return target, true, nil
}
