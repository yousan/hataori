package control

// DashboardSetupRequest is an owner-only local setup operation. A reference
// and version identify an intent; neither authorizes its caller. Since 4.2.
type DashboardSetupRequest struct {
	Action    string `json:"action"`
	Key       string `json:"key,omitempty"`
	Reference string `json:"reference,omitempty"`
	Version   string `json:"version,omitempty"`
	Listen    string `json:"listen,omitempty"`
}

// DashboardSetupStatus contains no sign-in material. Ready means the selected
// local listener was actually observed running, not merely configured.
type DashboardSetupStatus struct {
	Reference       string `json:"reference,omitempty"`
	Version         string `json:"version,omitempty"`
	State           string `json:"state"`
	Listen          string `json:"listen,omitempty"`
	Change          bool   `json:"change"`
	Applied         bool   `json:"applied"`
	RestartRequired bool   `json:"restart_required"`
	Ready           bool   `json:"ready"`
	Message         string `json:"message"`
}
