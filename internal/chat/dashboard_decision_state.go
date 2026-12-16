package chat

// dashboardDecisionStates are the decision states whose display label the
// owner's private decision reply may localize. Any other state, including an
// empty one, is shown exactly as the backend gave it.
var dashboardDecisionStates = map[string]bool{
	"pending":               true,
	"approved":              true,
	"denied":                true,
	"revoked":               true,
	"superseded":            true,
	"authorization_changed": true,
}

// dashboardDecisionStateLabel returns the display label of a decision state in
// the recipient's language. It only formats: it reads and changes no decision,
// grant or delivery, and falls back to the raw state whenever no exact label
// is available.
func dashboardDecisionStateLabel(language, state string) string {
	if !dashboardDecisionStates[state] {
		return state
	}
	return dashboardDecisionRender(language, "dashboard.state."+state, nil, state)
}
