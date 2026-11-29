package wire

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

func (c *Client) DashboardSetup(ctx context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	var out control.DashboardSetupStatus
	err := c.callSince(ctx, "4.2", "local dashboard setup", "DashboardSetup", r, &out)
	return out, err
}
