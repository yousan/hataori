package main

import (
	"os"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/instance"
)

// Tests supply fixture metadata; the daemon obtains its own host name,
// never a requester's or a remote worker's. Failure leaves it unknown.
var dashboardHostName = os.Hostname

func configureDashboardChat(fe *chat.FrontEnd, cfg *instance.Config) {
	if cfg.Dashboard != nil {
		if host, err := dashboardHostName(); err == nil {
			fe.SignInHost = host
		}
	}
}
