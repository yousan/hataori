package control

// DashboardAccessAction identifies a requester's shared pending/status actions.
// Owner decisions and personal sign-in retain separate permission checks.
func DashboardAccessAction(action string) bool {
	switch action {
	case "request", "request-status", "request-resume":
		return true
	}
	return false
}
