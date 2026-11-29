package control

// DashboardGrant identifies one approved intent, never a credential. Every use
// revalidates its instance, distinct identity, scope, route, version and owner.
type DashboardGrant struct {
	Instance  string `json:"instance"`
	Reference string `json:"reference"`
	Version   string `json:"version"`
	Requester string `json:"requester"`
	Identity  string `json:"identity"`
	Scope     string `json:"scope"`
	Route     string `json:"route"`
}

// DashboardDecisionAction is the current owner's private decision class.
func DashboardDecisionAction(action string) bool {
	switch action {
	case "request-review", "approve", "deny", "revoke":
		return true
	}
	return false
}
