package main

import (
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
)

func TestDashboardChatUsesOnlyItsOwnKnownHost(t *testing.T) {
	previous := dashboardHostName
	t.Cleanup(func() { dashboardHostName = previous })
	for _, unavailable := range []bool{false, true} {
		dashboardHostName = func() (string, error) {
			if unavailable {
				return "untrusted-on-error", errors.New("fixture failure")
			}
			return "fixture-instance", nil
		}
		fe := &chat.FrontEnd{SignInWay: control.WayWeb}
		cfg := &instance.Config{}
		// Use the decoded fixture type without any real instance metadata.
		cfg.Dashboard = &instance.Dashboard{}
		configureDashboardChat(fe, cfg)
		want := "fixture-instance"
		if unavailable {
			want = ""
		}
		if fe.SignInHost != want || fe.SignInWay != control.WayWeb {
			t.Fatal("host metadata was invented or selected route changed")
		}
	}
	dashboardHostName = func() (string, error) { t.Fatal("queried host without a dashboard"); return "", nil }
	configureDashboardChat(&chat.FrontEnd{}, &instance.Config{})
}
