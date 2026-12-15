package chat

// localDashboardSetupState translates only known local setup display labels.
// The backend state remains the source for explanation and readiness checks.
func localDashboardSetupState(state, language string) string {
	switch state {
	case "instructions_shown", "requested", "cancelled", "conflict", "restart_required", "ready", "not_ready":
	default:
		return state
	}
	catalog, err := loadDashboardSetupText()
	if err == nil {
		if text, err := catalog.Render("dashboard.state."+state, language, nil); err == nil {
			return text
		}
	}
	return state
}
