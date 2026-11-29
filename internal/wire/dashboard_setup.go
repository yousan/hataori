package wire

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

func (c *Client) DashboardSetup(ctx context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	var out control.DashboardSetupStatus
	since := "4.2"
	if control.DashboardAccessAction(r.Action) {
		since = "4.3"
	}
	if control.DashboardDecisionAction(r.Action) {
		since = "4.4"
	}
	err := c.callSince(ctx, since, "dashboard setup or pending access request", "DashboardSetup", r, &out)
	return out, err
}
