package chat

// localDashboardSetupMessage selects presentation from the backend state only.
// It does not establish readiness. Unknown states and the locally generated
// not_ready refusal keep their original text.
func localDashboardSetupMessage(state, message, language string) string {
	var kind dashboardSetupExplanationKind
	switch state {
	case "instructions_shown":
		kind = dashboardSetupExplanationPlanHelp
	case "requested":
		kind = dashboardSetupExplanationRequested
	case "cancelled":
		kind = dashboardSetupExplanationCancelled
	case "conflict":
		kind = dashboardSetupExplanationConflict
	case "restart_required":
		kind = dashboardSetupExplanationRestartRequired
	case "ready":
		kind = dashboardSetupExplanationReady
	default:
		return message
	}
	text, err := dashboardSetupExplanation(kind, language)
	if err != nil {
		return message
	}
	return text
}
