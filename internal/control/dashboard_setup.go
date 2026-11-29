package control

// DashboardSetupRequest selects owner setup or a scoped member request. A reference
// and version identify an intent; neither authorizes its caller. Since 4.2; member fields since 4.3.
type DashboardSetupRequest struct {
	Action    string `json:"action"`
	Key       string `json:"key,omitempty"`
	Reference string `json:"reference,omitempty"`
	Version   string `json:"version,omitempty"`
	Listen    string `json:"listen,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Route     string `json:"route,omitempty"`
}

// DashboardSetupStatus contains no sign-in material. Ready means the selected
// browser listener was actually observed running, not merely configured.
type DashboardSetupStatus struct {
	Reference           string          `json:"reference,omitempty"`
	Version             string          `json:"version,omitempty"`
	State               string          `json:"state"`
	Listen              string          `json:"listen,omitempty"`
	Change              bool            `json:"change"`
	Applied             bool            `json:"applied"`
	RestartRequired     bool            `json:"restart_required"`
	Ready               bool            `json:"ready"`
	Message             string          `json:"message"`
	Scope               string          `json:"scope,omitempty"`
	Route               string          `json:"route,omitempty"`
	Notification        string          `json:"notification,omitempty"`
	NotificationOutcome string          `json:"notification_outcome,omitempty"`
	Attempts            int             `json:"attempts,omitempty"`
	Requester           string          `json:"requester,omitempty"`
	Identity            string          `json:"identity,omitempty"`
	Grant               *DashboardGrant `json:"grant,omitempty"`
	Granted             bool            `json:"granted,omitempty"`
	RetryAt             int64           `json:"retry_at,omitempty"`
}
