package control

// DashboardAccessAction identifies notification-only actions on the shared
// pending/status operation. They never inherit owner setup or sign-in rights.
func DashboardAccessAction(action string) bool {
	switch action {
	case "request", "request-status", "request-resume":
		return true
	}
	return false
}
